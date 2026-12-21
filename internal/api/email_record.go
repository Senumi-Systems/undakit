package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/auth"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/email"
	"github.com/senumi-systems/undakit-engine/internal/orm"
)

const maxEmailTableFields = 20

type emailRecordRequest struct {
	Recipient string   `json:"recipient"`
	Fields    []string `json:"fields,omitempty"`
}

type emailRecordHistoryMetadata struct {
	Recipient string `json:"recipient"`
}

// HandleEmailRecord sends a permission-checked record summary to the verified
// actor or one explicitly supplied address. The operation audit records the
// attempt and outcome without persisting the record body.
func (h *Handler) HandleEmailRecord(c *gin.Context) {
	var request emailRecordRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		writeError(c, http.StatusBadRequest, "email.request_invalid", "A recipient is required", nil)
		return
	}
	execution, ok := requestExecution(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, "auth.execution_required", "A verified workspace session is required", nil)
		return
	}
	doctypeName, docName := c.Param("doctype"), c.Param("name")
	registry := h.siteRegistry(c)
	dt := registry.Get(doctypeName)
	if dt == nil || dt.ModuleOwnerID != "" || dt.IsChildTable {
		writeError(c, http.StatusNotFound, "resource.doctype_not_found", "Record type not found", nil)
		return
	}
	scope, forbidden := checkPerm(c, registry, dt.Name, "read")
	if forbidden {
		return
	}
	doc, err := h.siteTx(c).GetDocWithScope(dt, docName, scope)
	if err != nil {
		if err == orm.ErrNotFound {
			writeError(c, http.StatusNotFound, "resource.document_not_found", "Record not found", nil)
		} else {
			internalError(c, "record email access check failed", err)
		}
		return
	}
	recipient, err := emailRecipient(c, request.Recipient)
	if err != nil {
		writeError(c, http.StatusUnprocessableEntity, "email.recipient_invalid", err.Error(), nil)
		return
	}
	sender := h.runtimeService(c, c.GetString("site_name")).Mailer
	if sender == nil || !sender.Configured() {
		writeError(c, http.StatusConflict, "email.not_configured", "Outbound email is not configured for this workspace", nil)
		return
	}
	fields, err := recordEmailFields(dt, request.Fields)
	if err != nil {
		writeError(c, http.StatusBadRequest, "email.fields_invalid", "The requested record fields cannot be emailed", nil)
		return
	}
	values := docToMap(doc, dt, registry, fields)
	title := strings.TrimSpace(fmt.Sprint(values[dt.TitleField]))
	if title == "" || title == "<nil>" {
		title = docName
	}
	textBody, htmlBody := renderEmailRecord(dt.Name, docName, title, fields, values, dt)

	actor := execution.Actor()
	actorUser := strings.TrimSpace(actor.SubjectUserID)
	if actorUser == "" {
		actorUser = actor.PrincipalID
	}
	roles, _ := json.Marshal(actor.Roles)
	hash := sha256.Sum256([]byte(dt.Name + "\x00" + docName + "\x00" + recipient + "\x00" + strings.Join(fields, "\x00")))
	payloadHash := hex.EncodeToString(hash[:])
	operationID := contract.NewOperationID()
	auditID := contract.NewEventID()
	database, dialect := h.siteTx(c).DB, h.siteDialect(c)
	_, err = database.ExecContext(c.Request.Context(), db.Rebind(dialect, `INSERT INTO _undakit_operation_audit
		(id, site, operation_id, source, principal_type, principal_id, actor_user, actor_roles, command_name, doctype, doc_name, status, payload_hash)
		VALUES (?, ?, ?, 'api', ?, ?, ?, ?, 'record.email.send', ?, ?, 'sending', ?)`),
		auditID, c.GetString("site_name"), operationID, string(actor.PrincipalType), actor.PrincipalID, actorUser, string(roles), dt.Name, docName, payloadHash)
	if err != nil {
		internalError(c, "record email audit could not be started", err)
		return
	}
	sendErr := sender.SendContext(c.Request.Context(), &email.Message{
		To: []string{recipient}, Subject: safeEmailSubject("Record details: " + dt.Name + " - " + docName),
		TextBody: textBody, HTMLBody: htmlBody,
	})
	status, errorCode := "completed", ""
	if sendErr != nil {
		status, errorCode = "failed", "email.delivery_failed"
	}
	_, auditErr := database.ExecContext(c.Request.Context(), db.Rebind(dialect, `UPDATE _undakit_operation_audit SET status = ?, error_code = ? WHERE id = ? AND site = ? AND operation_id = ?`), status, errorCode, auditID, c.GetString("site_name"), operationID)
	if auditErr != nil {
		internalError(c, "record email audit outcome could not be saved", auditErr)
		return
	}
	maskedRecipient := maskEmailRecipient(recipient)
	historyJSON, marshalErr := json.Marshal(emailRecordHistoryMetadata{Recipient: maskedRecipient})
	if marshalErr != nil {
		internalError(c, "record email history could not be encoded", marshalErr)
		return
	}
	_, historyErr := database.ExecContext(c.Request.Context(), db.Rebind(dialect, `INSERT INTO _undakit_record_history
		(id, site, operation_id, doctype, doc_name, changes_json) VALUES (?, ?, ?, ?, ?, ?)`),
		contract.NewEventID(), c.GetString("site_name"), operationID, dt.Name, docName, string(historyJSON))
	if historyErr != nil {
		internalError(c, "record email history could not be saved", historyErr)
		return
	}
	if sendErr != nil {
		writeError(c, http.StatusBadGateway, "email.delivery_failed", "The email provider could not deliver this record", nil)
		return
	}
	c.JSON(http.StatusOK, Response{Data: gin.H{"sent": true, "recipient": maskedRecipient}})
}

func maskEmailRecipient(recipient string) string {
	parts := strings.SplitN(recipient, "@", 2)
	if len(parts) != 2 {
		return "***"
	}
	local := []rune(parts[0])
	if len(local) <= 2 {
		return "***@" + parts[1]
	}
	return string(local[:2]) + "***@" + parts[1]
}

func emailRecipient(c *gin.Context, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if strings.EqualFold(requested, "me") {
		if value, exists := c.Get("user_obj"); exists {
			if user, ok := value.(*auth.User); ok && user != nil {
				requested = strings.TrimSpace(user.Email)
			}
		}
		if requested == "" {
			return "", fmt.Errorf("Add an email address to your account or choose another recipient")
		}
	}
	if len(requested) > 254 || strings.ContainsAny(requested, "\r\n") {
		return "", fmt.Errorf("Enter one valid email address")
	}
	address, err := mail.ParseAddress(requested)
	if err != nil || address.Name != "" || !strings.EqualFold(address.Address, requested) {
		return "", fmt.Errorf("Enter one valid email address")
	}
	return address.Address, nil
}

func recordEmailFields(dt *doctype.DocType, requested []string) ([]string, error) {
	allowed := make(map[string]bool, len(dt.Fields))
	for _, field := range dt.DataFields() {
		if !field.Hidden && field.Fieldtype != "Password" && field.Fieldtype != "Table" {
			allowed[field.Fieldname] = true
		}
	}
	if len(requested) == 0 {
		for _, field := range dt.DataFields() {
			if allowed[field.Fieldname] && (field.InListView || field.Fieldname == dt.TitleField) {
				requested = append(requested, field.Fieldname)
			}
		}
	}
	if len(requested) > maxEmailTableFields {
		return nil, fmt.Errorf("Choose no more than %d visible fields", maxEmailTableFields)
	}
	out := make([]string, 0, len(requested))
	seen := make(map[string]bool, len(requested))
	for _, name := range requested {
		name = strings.TrimSpace(name)
		if name == "name" || seen[name] {
			continue
		}
		if !allowed[name] {
			return nil, fmt.Errorf("A requested field is hidden or unavailable")
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

func renderEmailRecord(doctypeName, docName, title string, fieldNames []string, values map[string]any, dt *doctype.DocType) (string, string) {
	labels := make(map[string]string, len(dt.Fields))
	for _, field := range dt.DataFields() {
		labels[field.Fieldname] = strings.TrimSpace(field.Label)
	}
	var plain strings.Builder
	var body strings.Builder
	fmt.Fprintf(&plain, "%s\n%s\nRecord reference: %s\n\n", doctypeName, title, docName)
	fmt.Fprintf(&body, "<main><p style=\"color:#426b87;font-size:11px;font-weight:700;letter-spacing:1px;text-transform:uppercase\">%s</p><h1 style=\"font-family:Georgia,serif;color:#1f3246\">%s</h1><p>Record reference: <strong>%s</strong></p><table style=\"width:100%%;border-collapse:collapse\">", html.EscapeString(doctypeName), html.EscapeString(title), html.EscapeString(docName))
	for _, name := range fieldNames {
		label := labels[name]
		if label == "" {
			label = name
		}
		value := emailDisplayValue(values[name])
		fmt.Fprintf(&plain, "%s: %s\n", label, value)
		fmt.Fprintf(&body, "<tr><th style=\"padding:9px;border-bottom:1px solid #d8e0e7;text-align:left;color:#536575\">%s</th><td style=\"padding:9px;border-bottom:1px solid #d8e0e7\">%s</td></tr>", html.EscapeString(label), html.EscapeString(value))
	}
	body.WriteString("</table><p style=\"margin-top:24px;color:#758391;font-size:11px\">Sent from the workspace record view.</p></main>")
	return plain.String(), body.String()
}

func emailDisplayValue(value any) string {
	if value == nil {
		return "—"
	}
	switch typed := value.(type) {
	case time.Time:
		return typed.Format(time.RFC3339)
	case bool:
		return strconv.FormatBool(typed)
	case []any:
		if len(typed) == 0 {
			return "—"
		}
		return fmt.Sprintf("%d rows", len(typed))
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func safeEmailSubject(value string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(strings.TrimSpace(value))
}
