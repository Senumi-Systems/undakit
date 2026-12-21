package api

import (
	"bytes"
	"encoding/csv"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
)

func TestExportRequiresVerifiedTenantExecution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/api/v1/resource/Request/export", strings.NewReader(`{"recipient":"reader@example.test"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Params = gin.Params{{Key: "doctype", Value: "Request"}}
	(&Handler{}).HandleExport(ctx)
	if recorder.Code != 401 {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestExportCSVProtectsFormulaValuesAndPreservesNumericValues(t *testing.T) {
	dt := &doctype.DocType{Name: "Request", Fields: []doctype.Field{{Fieldname: "subject", Label: "Subject"}, {Fieldname: "amount", Label: "Amount"}}}
	data, err := exportCSV(dt, []string{"subject", "amount"}, []map[string]any{{"name": "REQ-1", "subject": " =HYPERLINK(\"https://bad\")", "amount": -12.5}})
	if err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0][0] != "Name" || records[1][0] != "REQ-1" || records[1][1] != "' =HYPERLINK(\"https://bad\")" || records[1][2] != "-12.5" {
		t.Fatalf("CSV records = %#v", records)
	}
}

func TestSafeExportFilename(t *testing.T) {
	if got := safeExportFilename("Service Request", "csv"); got != "service-request-export.csv" {
		t.Fatalf("filename = %q", got)
	}
}

func TestRenderExportCreatesServerSidePDF(t *testing.T) {
	dt := &doctype.DocType{Name: "Service Request", Fields: []doctype.Field{{Fieldname: "subject", Label: "Request"}}}
	data, contentType, ext, err := renderExport(dt, []string{"subject"}, []map[string]any{{"name": "SR-1", "subject": "Repair printer"}}, "pdf")
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "application/pdf" || ext != "pdf" || !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatalf("PDF export metadata/content invalid: %s .%s %q", contentType, ext, data[:min(8, len(data))])
	}
}
