package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
)

type formResponse struct {
	ID         string            `json:"id"`
	Form       string            `json:"form"`
	Route      string            `json:"route"`
	Version    uint64            `json:"form_version"`
	CreatedAt  string            `json:"created_at"`
	Answers    map[string]any    `json:"answers"`
	URLContext map[string]string `json:"url_context,omitempty"`
}

var publicFormURLContextExportFields = []struct{ field, label string }{
	{"utm_source", "URL · Campaign source"}, {"utm_medium", "URL · Campaign medium"},
	{"utm_campaign", "URL · Campaign"}, {"utm_content", "URL · Campaign content"},
	{"source", "URL · Source code"}, {"locale", "URL · Locale"},
	{"product", "URL · Product code"}, {"event", "URL · Event code"},
}

func (h *Handler) ownerForm(c *gin.Context) *doctype.View {
	if !requireAdmin(c) {
		return nil
	}
	route := strings.TrimSpace(c.Query("route"))
	if route == "" || len(route) > 512 {
		writeError(c, http.StatusBadRequest, "validation.required_field", "A valid form route is required", nil)
		return nil
	}
	reg := h.siteRegistry(c)
	if reg == nil || reg.Views == nil {
		writeError(c, http.StatusNotFound, "view.not_found", "Form not found", nil)
		return nil
	}
	view := reg.Views.GetByRoute(route)
	if view == nil || view.Name == "" {
		writeError(c, http.StatusNotFound, "view.not_found", "Form not found", nil)
		return nil
	}
	return view
}

func (h *Handler) HandleFormResponseList(c *gin.Context) {
	view := h.ownerForm(c)
	if view == nil {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if limit < 1 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	db := h.siteTx(c).DB
	site := siteName(c)
	var total int64
	if err := db.QueryRowContext(c.Request.Context(), h.siteQuery(c, `SELECT COUNT(*) FROM _undakit_form_response WHERE site=? AND form_name=?`), site, view.Name).Scan(&total); err != nil {
		internalError(c, "counting form responses", err)
		return
	}
	rows, err := db.QueryContext(c.Request.Context(), h.siteQuery(c, `SELECT id,form_version,created_at,answers FROM _undakit_form_response WHERE site=? AND form_name=? ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?`), site, view.Name, limit, offset)
	if err != nil {
		internalError(c, "listing form responses", err)
		return
	}
	defer rows.Close()
	items := []formResponse{}
	for rows.Next() {
		var item formResponse
		var raw string
		item.Form = view.Name
		item.Route = view.Route
		if err := rows.Scan(&item.ID, &item.Version, &item.CreatedAt, &raw); err != nil {
			internalError(c, "reading form response", err)
			return
		}
		if err := json.Unmarshal([]byte(raw), &item.Answers); err != nil {
			internalError(c, "decoding form response", err)
			return
		}
		item.URLContext = formResponseURLContext(item.Answers)
		item.Answers = unwrapFormResponseAnswers(item.Answers)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		internalError(c, "listing form responses", err)
		return
	}
	c.JSON(http.StatusOK, Response{Data: items, Meta: &Meta{Total: int(total)}})
}

func (h *Handler) HandleFormResponseDetail(c *gin.Context) {
	view := h.ownerForm(c)
	if view == nil {
		return
	}
	var item formResponse
	var raw string
	err := h.siteTx(c).DB.QueryRowContext(c.Request.Context(), h.siteQuery(c, `SELECT id,form_version,created_at,answers FROM _undakit_form_response WHERE site=? AND form_name=? AND id=?`), siteName(c), view.Name, c.Param("id")).Scan(&item.ID, &item.Version, &item.CreatedAt, &raw)
	if err != nil {
		writeError(c, http.StatusNotFound, "form_response.not_found", "Form response not found", nil)
		return
	}
	if err := json.Unmarshal([]byte(raw), &item.Answers); err != nil {
		internalError(c, "decoding form response", err)
		return
	}
	item.URLContext = formResponseURLContext(item.Answers)
	item.Answers = unwrapFormResponseAnswers(item.Answers)
	item.Form, item.Route = view.Name, view.Route
	c.JSON(http.StatusOK, Response{Data: item})
}

func unwrapFormResponseAnswers(values map[string]any) map[string]any {
	if answers, ok := values["answers_json"].(map[string]any); ok {
		if nested, _, valid := publicFormAnswerEnvelope(answers); valid {
			return nested
		}
		return answers
	}
	return values
}

func formResponseURLContext(values map[string]any) map[string]string {
	answers, ok := values["answers_json"].(map[string]any)
	if !ok {
		return nil
	}
	_, rawContext, valid := publicFormAnswerEnvelope(answers)
	if !valid || len(rawContext) == 0 {
		return nil
	}
	context := make(map[string]string, len(rawContext))
	for key, value := range rawContext {
		if text, ok := value.(string); ok {
			context[key] = text
		}
	}
	if len(context) == 0 {
		return nil
	}
	return context
}

// publicFormAnswerEnvelope unwraps the optional schema-neutral answers and URL
// context envelope. Its outer key is intentionally opaque to Engine.
func publicFormAnswerEnvelope(values map[string]any) (map[string]any, map[string]any, bool) {
	if len(values) != 1 {
		return nil, nil, false
	}
	for _, value := range values {
		envelope, ok := value.(map[string]any)
		if !ok || len(envelope) != 2 {
			return nil, nil, false
		}
		answers, answersOK := envelope["answers"].(map[string]any)
		context, contextOK := envelope["url_context"].(map[string]any)
		return answers, context, answersOK && contextOK
	}
	return nil, nil, false
}

func (h *Handler) HandleFormResponseExport(c *gin.Context) {
	view := h.ownerForm(c)
	if view == nil {
		return
	}
	fields, labels := publicFormExportFields(view.Components)
	header := []string{"Response ID", "Submitted at"}
	for _, field := range fields {
		label := labels[field]
		if label == "" {
			label = field
		}
		header = append(header, spreadsheetSafe(label))
	}
	rows, err := h.siteTx(c).DB.QueryContext(c.Request.Context(), h.siteQuery(c, `SELECT id,created_at,answers FROM _undakit_form_response WHERE site=? AND form_name=? ORDER BY created_at DESC,id DESC LIMIT 5000`), siteName(c), view.Name)
	if err != nil {
		internalError(c, "exporting form responses", err)
		return
	}
	defer rows.Close()
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="form-responses.csv"`)
	w := csv.NewWriter(c.Writer)
	_ = w.Write(header)
	for rows.Next() {
		var id, created, answers string
		if err := rows.Scan(&id, &created, &answers); err != nil {
			return
		}
		var values map[string]any
		if err := json.Unmarshal([]byte(answers), &values); err != nil {
			continue
		}
		record := []string{spreadsheetSafe(id), spreadsheetSafe(created)}
		exportValues := responseExportValues(values)
		for _, field := range fields {
			if field == "answers_json" {
				exportValues = values
			}
			record = append(record, spreadsheetSafe(exportAnswer(exportValues[field])))
		}
		_ = w.Write(record)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		c.Error(fmt.Errorf("write form response CSV: %w", err))
	}
}

func publicFormExportFields(components []doctype.ViewComponent) ([]string, map[string]string) {
	for _, component := range components {
		if component.Type == "public_form" && component.Bindings != nil {
			fields := []string{}
			seen := map[string]bool{}
			labels := map[string]string{}
			var questions []struct {
				Field string `json:"field"`
				Label string `json:"label"`
			}
			if json.Unmarshal([]byte(component.Bindings["questions"]), &questions) == nil {
				for _, question := range questions {
					field := strings.TrimSpace(question.Field)
					if field != "" && !seen[field] {
						seen[field] = true
						fields = append(fields, field)
						labels[field] = question.Label
					}
				}
			}
			for _, field := range strings.Split(component.Bindings["fields"], ",") {
				field = strings.TrimSpace(field)
				if field != "" && field != "answers_json" && !seen[field] {
					seen[field] = true
					fields = append(fields, field)
				}
			}
			var configuredLabels map[string]string
			_ = json.Unmarshal([]byte(component.Bindings["labels"]), &configuredLabels)
			for field, label := range configuredLabels {
				if labels[field] == "" {
					labels[field] = label
				}
			}
			for _, item := range publicFormURLContextExportFields {
				if !seen[item.field] {
					seen[item.field] = true
					fields = append(fields, item.field)
					labels[item.field] = item.label
				}
			}
			if len(fields) == 0 && component.Bindings["fields"] == "answers_json" {
				fields = []string{"answers_json"}
			}
			return fields, labels
		}
		if fields, labels := publicFormExportFields(component.Components); len(fields) > 0 {
			return fields, labels
		}
	}
	return nil, map[string]string{}
}

func exportAnswer(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			parts = append(parts, fmt.Sprint(item))
		}
		return strings.Join(parts, "; ")
	case map[string]any:
		raw, _ := json.Marshal(v)
		return string(raw)
	default:
		return fmt.Sprint(v)
	}
}

func responseExportValues(values map[string]any) map[string]any {
	if nested, ok := values["answers_json"].(map[string]any); ok {
		if result, context, valid := publicFormAnswerEnvelope(nested); valid {
			if result == nil {
				result = map[string]any{}
			}
			for key, value := range context {
				result[key] = value
			}
			return result
		}
		return nested
	}
	return values
}

func spreadsheetSafe(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n\v\f\x00\x1b")
	if trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}
