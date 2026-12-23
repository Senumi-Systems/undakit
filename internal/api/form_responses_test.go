package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/orm"
	"github.com/senumi-systems/undakit-engine/internal/policy"
)

func TestFormResponseOwnerCanResolveUnpublishedFormAndExportBindings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	reg := doctype.NewRegistry()
	reg.Views.Register(&doctype.View{Name: "Paused form", Route: "/paused", Components: []doctype.ViewComponent{{
		ID: "form", Type: "public_form", Bindings: map[string]string{"fields": "rating,comment", "labels": `{"rating":"Score","comment":"Tell us"}`},
	}}})
	execution, err := policy.NewVerifiedExecution(contract.TenantID("tenant-a"), contract.ActorContext{PrincipalID: "owner", PrincipalType: contract.PrincipalHuman, Site: "tenant-host", Roles: []string{doctype.AdminRole}})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/system/forms/responses?route=%2Fpaused", nil)
	ctx.Set("policy_execution", execution)
	ctx.Set("site_name", "tenant-host")
	ctx.Set("site_id", "tenant-a")
	ctx.Set("site_registry", reg)
	handler := &Handler{}
	view := handler.ownerForm(ctx)
	if view == nil || view.Name != "Paused form" {
		t.Fatalf("owner lookup failed for unpublished form: %s", recorder.Body.String())
	}
	fields, labels := publicFormExportFields(view.Components)
	if len(fields) != 10 || fields[0] != "rating" || fields[1] != "comment" || labels["rating"] != "Score" || fields[2] != "utm_source" || labels["utm_campaign"] != "URL · Campaign" {
		t.Fatalf("export bindings = %v %#v", fields, labels)
	}
	nested := responseExportValues(map[string]any{"answers_json": map[string]any{"rating": 5}})
	if exportAnswer(nested["rating"]) != "5" {
		t.Fatalf("unwrapped answers = %#v", nested)
	}
	wrapped := map[string]any{"answers_json": map[string]any{"__public_form": map[string]any{
		"answers": map[string]any{"rating": 4}, "url_context": map[string]any{"utm_source": "newsletter"},
	}}}
	if exportAnswer(responseExportValues(wrapped)["rating"]) != "4" || exportAnswer(responseExportValues(wrapped)["utm_source"]) != "newsletter" || formResponseURLContext(wrapped)["utm_source"] != "newsletter" {
		t.Fatalf("URL context was not separated for owner response: %#v", wrapped)
	}
}

func TestFormResponseListScopesTenantAndFormAndCapsPagination(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	reg := doctype.NewRegistry()
	reg.Views.Register(&doctype.View{Name: "Feedback", Route: "/feedback"})
	execution, err := policy.NewVerifiedExecution(contract.TenantID("tenant-a"), contract.ActorContext{PrincipalID: "owner", PrincipalType: contract.PrincipalHuman, Site: "tenant-host", Roles: []string{doctype.AdminRole}})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM _undakit_form_response WHERE site=\? AND form_name=\?`).WithArgs("tenant-host", "Feedback").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT id,form_version,created_at,answers FROM _undakit_form_response WHERE site=\? AND form_name=\? ORDER BY created_at DESC,id DESC LIMIT \? OFFSET \?`).WithArgs("tenant-host", "Feedback", 100, 7).WillReturnRows(sqlmock.NewRows([]string{"id", "form_version", "created_at", "answers"}).AddRow("response-1", 4, "2026-12-21 09:00:00", `{"answers_json":{"rating":5}}`))
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/system/forms/responses?route=%2Ffeedback&limit=999&offset=7", nil)
	ctx.Set("policy_execution", execution)
	ctx.Set("site_name", "tenant-host")
	ctx.Set("site_id", "tenant-a")
	ctx.Set("site_registry", reg)
	ctx.Set("site_db", database)
	ctx.Set("site_db_type", "libsql")
	handler := &Handler{TxManager: &orm.TxManager{DB: database, Registry: reg, Dialect: db.Resolve("libsql")}}
	handler.HandleFormResponseList(ctx)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"answers":{"rating":5}`) {
		t.Fatalf("list status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestUnwrapFormResponseAnswersPreservesLegacyTopLevelShape(t *testing.T) {
	wrapped := unwrapFormResponseAnswers(map[string]any{"answers_json": map[string]any{"question_a": "Great"}})
	if wrapped["question_a"] != "Great" {
		t.Fatalf("wrapped response answers=%#v", wrapped)
	}
	legacy := unwrapFormResponseAnswers(map[string]any{"question_a": "Legacy"})
	if legacy["question_a"] != "Legacy" {
		t.Fatalf("legacy response answers=%#v", legacy)
	}
}

func TestFormResponseOwnerRejectsUnverifiedAndExportEscapesSpreadsheetFormulas(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/system/forms/responses?route=%2Ffeedback", nil)
	if (&Handler{}).ownerForm(ctx) != nil || recorder.Code != http.StatusForbidden {
		t.Fatalf("unverified owner status=%d", recorder.Code)
	}
	for input, want := range map[string]string{"=2+2": "'=2+2", " \t@SUM(A1)": "' \t@SUM(A1)", "plain text": "plain text", "-5": "'-5"} {
		if got := spreadsheetSafe(input); got != want {
			t.Errorf("spreadsheetSafe(%q)=%q, want %q", input, got, want)
		}
	}
	if got := exportAnswer([]any{"one", "two"}); got != "one; two" {
		t.Fatalf("multi-select export = %q", got)
	}
}
