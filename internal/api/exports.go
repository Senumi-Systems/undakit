package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/emailjobs"
	"github.com/senumi-systems/undakit-engine/internal/orm"
	"github.com/senumi-systems/undakit-engine/internal/policy"
	"github.com/senumi-systems/undakit-engine/internal/print"
)

const (
	maxExportRows         = 5000
	maxSelectedExportRows = 500
	maxExportBytes        = 12 << 20
)

type exportRequest struct {
	Recipient string   `json:"recipient"`
	Format    string   `json:"format"`
	Fields    []string `json:"fields,omitempty"`
	Filters   string   `json:"filters,omitempty"`
	Search    string   `json:"search,omitempty"`
	OrderBy   string   `json:"order_by,omitempty"`
	Names     []string `json:"names,omitempty"`
}

// reportExportRequest carries the CSV snapshot already visible in the caller's
// Insights view. Insights access is checked by the route; delivery is queued by
// the Engine so the browser does not send mail itself.
type reportExportRequest struct {
	Recipient string `json:"recipient"`
	Title     string `json:"title"`
	Period    string `json:"period"`
	CSV       string `json:"csv"`
}

type exportJobResponse struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Recipient string    `json:"recipient"`
	ErrorCode string    `json:"error_code,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// HandleExportRecord and HandleExportList create a tenant-scoped email job.
// Record reads and list queries are authorized synchronously before the
// immutable export bytes are placed in the durable delivery queue.
func (h *Handler) HandleExport(c *gin.Context) {
	if _, ok := requestExecution(c); !ok {
		writeError(c, http.StatusUnauthorized, "auth.execution_required", "A verified workspace session is required", nil)
		return
	}
	var request exportRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		writeError(c, http.StatusBadRequest, "export.request_invalid", "Export details are invalid", nil)
		return
	}
	if request.Format == "" {
		request.Format = "csv"
	}
	if request.Format != "csv" && request.Format != "pdf" {
		writeError(c, http.StatusUnprocessableEntity, "export.format_unsupported", "Choose CSV or PDF", nil)
		return
	}
	recipient, err := emailRecipient(c, request.Recipient)
	if err != nil {
		writeError(c, http.StatusUnprocessableEntity, "email.recipient_invalid", err.Error(), nil)
		return
	}
	siteName := c.GetString("site_name")
	services := h.runtimeService(c, siteName)
	if services.Mailer == nil || !services.Mailer.Configured() {
		writeError(c, http.StatusConflict, "email.not_configured", "Outbound email is not configured for this workspace", nil)
		return
	}
	registry := h.siteRegistry(c)
	doctypeName := c.Param("doctype")
	dt := registry.Get(doctypeName)
	if dt == nil || dt.ModuleOwnerID != "" || dt.IsChildTable {
		writeError(c, http.StatusNotFound, "resource.doctype_not_found", "Record type not found", nil)
		return
	}
	scope, forbidden := checkPerm(c, registry, dt.Name, "read")
	if forbidden {
		return
	}
	fields, err := recordEmailFields(dt, request.Fields)
	if err != nil {
		writeError(c, http.StatusBadRequest, "export.fields_invalid", err.Error(), nil)
		return
	}
	request.Fields = fields
	rows, err := h.exportRows(c, dt, scope, request)
	if err != nil {
		if err == orm.ErrNotFound {
			writeError(c, http.StatusNotFound, "resource.document_not_found", "A selected record could not be found", nil)
		} else {
			writeError(c, http.StatusUnprocessableEntity, "export.query_failed", "The export query could not be completed", nil)
		}
		return
	}
	if len(rows) == 0 {
		writeError(c, http.StatusUnprocessableEntity, "export.empty", "There are no records to export", nil)
		return
	}
	attachment, contentType, extension, err := renderExport(dt, fields, rows, request.Format)
	if err != nil {
		internalError(c, "export could not be rendered", err)
		return
	}
	if len(attachment) > maxExportBytes {
		writeError(c, http.StatusRequestEntityTooLarge, "export.too_large", "This export is too large to email. Narrow the results or choose fewer fields.", nil)
		return
	}
	actor := actorID(c)
	store, err := emailjobs.NewStore(h.siteTx(c).DB, h.siteDialect(c))
	if err != nil {
		internalError(c, "export queue unavailable", err)
		return
	}
	job := emailjobs.Job{
		ID: string(contract.NewEventID()), Site: siteName, Actor: actor, Recipient: recipient,
		Subject:  fmt.Sprintf("%s export: %d records", dt.Name, len(rows)),
		Body:     fmt.Sprintf("Your %s export is attached (%d records).", dt.Name, len(rows)),
		Filename: safeExportFilename(dt.Name, extension), ContentType: contentType, Data: attachment,
	}
	if err := store.Enqueue(c.Request.Context(), job); err != nil {
		internalError(c, "export job could not be queued", err)
		return
	}
	c.JSON(http.StatusAccepted, Response{Data: exportJobResponse{ID: job.ID, Status: "queued", Recipient: maskEmailRecipient(recipient), CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}})
}

// HandleReportExport queues an Insights CSV snapshot for email delivery. The
// report query itself has already passed the Engine's Insights and metric
// permissions before its results reached the UI.
func (h *Handler) HandleReportExport(c *gin.Context) {
	if _, ok := requestExecution(c); !ok {
		writeError(c, http.StatusUnauthorized, "auth.execution_required", "A verified workspace session is required", nil)
		return
	}
	var request reportExportRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxExportBytes+(64<<10))
	if err := c.ShouldBindJSON(&request); err != nil {
		writeError(c, http.StatusBadRequest, "export.request_invalid", "Export details are invalid", nil)
		return
	}
	title := strings.TrimSpace(request.Title)
	period := strings.TrimSpace(request.Period)
	data := []byte(request.CSV)
	if title == "" || len(title) > 160 || len(period) > 120 || len(data) == 0 || len(data) > maxExportBytes {
		writeError(c, http.StatusUnprocessableEntity, "export.report_invalid", "The report is empty or too large to email", nil)
		return
	}
	recipient, err := emailRecipient(c, request.Recipient)
	if err != nil {
		writeError(c, http.StatusUnprocessableEntity, "email.recipient_invalid", err.Error(), nil)
		return
	}
	services := h.runtimeService(c, c.GetString("site_name"))
	if services.Mailer == nil || !services.Mailer.Configured() {
		writeError(c, http.StatusConflict, "email.not_configured", "Outbound email is not configured for this workspace", nil)
		return
	}
	store, err := emailjobs.NewStore(h.siteTx(c).DB, h.siteDialect(c))
	if err != nil {
		internalError(c, "report export queue unavailable", err)
		return
	}
	job := emailjobs.Job{
		ID: string(contract.NewEventID()), Site: c.GetString("site_name"), Actor: actorID(c), Recipient: recipient,
		Subject: "Report: " + title, Body: fmt.Sprintf("Your %s report is attached. %s", title, period),
		Filename: safeExportFilename(title, "csv"), ContentType: "text/csv; charset=utf-8", Data: data,
	}
	if err := store.Enqueue(c.Request.Context(), job); err != nil {
		internalError(c, "report export could not be queued", err)
		return
	}
	now := time.Now().UTC()
	c.JSON(http.StatusAccepted, Response{Data: exportJobResponse{ID: job.ID, Status: "queued", Recipient: maskEmailRecipient(recipient), CreatedAt: now, UpdatedAt: now}})
}

func actorID(c *gin.Context) string {
	execution, ok := requestExecution(c)
	if !ok {
		return ""
	}
	actor := strings.TrimSpace(execution.Actor().SubjectUserID)
	if actor == "" {
		actor = execution.Actor().PrincipalID
	}
	return actor
}

func (h *Handler) exportRows(c *gin.Context, dt *doctype.DocType, scope policy.RowScope, request exportRequest) ([]map[string]any, error) {
	names := append([]string(nil), request.Names...)
	if recordName := strings.TrimSpace(c.Param("name")); recordName != "" {
		names = []string{recordName}
	}
	if len(names) > maxSelectedExportRows {
		return nil, fmt.Errorf("select no more than %d records", maxSelectedExportRows)
	}
	rows := make([]map[string]any, 0, len(names))
	if len(names) > 0 {
		seen := make(map[string]bool, len(names))
		for _, name := range names {
			name = strings.TrimSpace(name)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			doc, err := h.siteTx(c).GetDocWithScope(dt, name, scope)
			if err != nil {
				return nil, err
			}
			rows = append(rows, docToMap(doc, dt, h.siteRegistry(c), request.Fields))
		}
		return rows, nil
	}
	if strings.ContainsAny(request.Search, "\r\n") || len([]rune(request.Search)) > 128 {
		return nil, fmt.Errorf("invalid search")
	}
	limit := maxExportRows + 1
	docs, _, err := h.siteTx(c).GetListWithScope(dt, request.Filters, request.OrderBy, limit, 0, scope, request.Fields, request.Search)
	if err != nil {
		return nil, err
	}
	if len(docs) > maxExportRows {
		return nil, fmt.Errorf("export exceeds %d records", maxExportRows)
	}
	for _, doc := range docs {
		rows = append(rows, docToMap(doc, dt, h.siteRegistry(c), request.Fields))
	}
	return rows, nil
}

func renderExport(dt *doctype.DocType, fields []string, rows []map[string]any, format string) ([]byte, string, string, error) {
	if format == "pdf" {
		headers := make([]string, 0, len(fields)+1)
		headers = append(headers, "Name")
		for _, name := range fields {
			headers = append(headers, exportFieldLabel(dt, name))
		}
		values := make([][]string, 0, len(rows))
		for _, row := range rows {
			line := []string{csvCell(row["name"])}
			for _, name := range fields {
				line = append(line, csvCell(row[name]))
			}
			values = append(values, line)
		}
		pdfBytes, err := print.RenderTablePDF(dt.Name+" Export", fmt.Sprintf("%d records · %s", len(rows), time.Now().UTC().Format("02 Jan 2006")), headers, values, time.Now().UTC())
		return pdfBytes, "application/pdf", "pdf", err
	}
	csvBytes, err := exportCSV(dt, fields, rows)
	return csvBytes, "text/csv; charset=utf-8", "csv", err
}

func exportCSV(dt *doctype.DocType, fields []string, rows []map[string]any) ([]byte, error) {
	var output bytes.Buffer
	w := csv.NewWriter(&output)
	header := make([]string, 0, len(fields)+1)
	header = append(header, "Name")
	for _, name := range fields {
		header = append(header, exportFieldLabel(dt, name))
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, row := range rows {
		values := make([]string, 0, len(fields)+1)
		values = append(values, csvCell(row["name"]))
		for _, name := range fields {
			values = append(values, csvCell(row[name]))
		}
		if err := w.Write(values); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func csvCell(value any) string {
	if value == nil {
		return ""
	}
	switch value.(type) {
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return fmt.Sprint(value)
	}
	text := fmt.Sprint(value)
	probe := strings.TrimLeft(text, " \t\r\n")
	if probe != "" && strings.ContainsRune("=+-@", rune(probe[0])) {
		return "'" + text
	}
	return text
}

func exportFieldLabel(dt *doctype.DocType, name string) string {
	for _, field := range dt.DataFields() {
		if field.Fieldname == name && strings.TrimSpace(field.Label) != "" {
			return strings.TrimSpace(field.Label)
		}
	}
	return name
}

func safeExportFilename(doctypeName, extension string) string {
	name := strings.ReplaceAll(doctypeName, " ", "-")
	name = filepath.Base(name)
	if name == "" || name == "." {
		name = "records"
	}
	return strings.ToLower(name) + "-export." + extension
}

func (h *Handler) HandleExportStatus(c *gin.Context) {
	execution, ok := requestExecution(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, "auth.execution_required", "A verified workspace session is required", nil)
		return
	}
	actor := strings.TrimSpace(execution.Actor().SubjectUserID)
	if actor == "" {
		actor = execution.Actor().PrincipalID
	}
	store, err := emailjobs.NewStore(h.siteTx(c).DB, h.siteDialect(c))
	if err != nil {
		internalError(c, "export queue unavailable", err)
		return
	}
	job, err := store.Get(c.Request.Context(), c.GetString("site_name"), actor, c.Param("id"))
	if err == emailjobs.ErrNotFound {
		notFoundError(c, "export.not_found", "Export job not found", nil)
		return
	}
	if err != nil {
		internalError(c, "export job could not be read", err)
		return
	}
	c.JSON(http.StatusOK, Response{Data: exportJobResponse{ID: job.ID, Status: job.Status, Recipient: maskEmailRecipient(job.Recipient), ErrorCode: job.ErrorCode, CreatedAt: job.CreatedAt, UpdatedAt: job.UpdatedAt}})
}
