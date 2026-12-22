package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-sql-driver/mysql"
	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/orm"
)

func formTestRegistry() *doctype.Registry {
	reg := doctype.NewRegistry()
	reg.Register(&doctype.DocType{Name: "Feedback", PublicAccess: &doctype.PublicAccess{Enabled: true, Fields: []string{"message"}}})
	reg.Views.Register(&doctype.View{
		Name: "Feedback form", Route: "/feedback", SourceDocType: "Feedback",
		PublicAccess: &doctype.ViewPublicAccess{Enabled: true, AllowMutations: true, Components: []string{"form"}},
		Components:   []doctype.ViewComponent{{ID: "form", Type: "public_form"}},
	})
	return reg
}

func TestFormAnalyticsPublicEndpointDeduplicatesPerEventAndTenant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	reg := formTestRegistry()
	handler := &Handler{TxManager: &orm.TxManager{DB: database, Registry: reg, Dialect: db.Resolve("libsql")}}

	request := func(site, kind string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/v/forms/analytics?route=%2Ffeedback", strings.NewReader(`{"event":"`+kind+`","event_id":"stable-session-event-123456"}`))
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Set("site_db", database)
		ctx.Set("site_registry", reg)
		ctx.Set("site_name", site)
		handler.HandlePublicFormAnalytics(ctx)
		return recorder
	}

	expectFresh := func(site, kind string) {
		t.Helper()
		mock.ExpectBegin()
		mock.ExpectExec(`DELETE FROM _undakit_form_analytics_receipt`).WithArgs(site, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec(`INSERT OR IGNORE INTO _undakit_form_analytics_receipt`).WithArgs(site, "/feedback", sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(`INSERT INTO _undakit_form_analytics_daily`).WithArgs(site, "/feedback", sqlmock.AnyArg(), kind, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()
	}
	expectFresh("tenant-a", "opened")
	if got := request("tenant-a", "opened"); got.Code != http.StatusAccepted {
		t.Fatalf("first opened status=%d body=%s", got.Code, got.Body)
	}
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM _undakit_form_analytics_receipt`).WithArgs("tenant-a", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT OR IGNORE INTO _undakit_form_analytics_receipt`).WithArgs("tenant-a", "/feedback", sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	if got := request("tenant-a", "opened"); got.Code != http.StatusAccepted {
		t.Fatalf("duplicate opened status=%d body=%s", got.Code, got.Body)
	}
	// The client reuses its session event id for started; event kind is part of
	// the hash so started is not suppressed by the opened receipt.
	expectFresh("tenant-a", "started")
	if got := request("tenant-a", "started"); got.Code != http.StatusAccepted {
		t.Fatalf("started status=%d body=%s", got.Code, got.Body)
	}
	// The same event id under another tenant is independent because tenant id is
	// part of both the receipt primary key and aggregate key.
	expectFresh("tenant-b", "opened")
	if got := request("tenant-b", "opened"); got.Code != http.StatusAccepted {
		t.Fatalf("other tenant opened status=%d body=%s", got.Code, got.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestFormAnalyticsRetriesMySQLDeadlock(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	reg := formTestRegistry()
	handler := &Handler{TxManager: &orm.TxManager{DB: database, Registry: reg, Dialect: db.Resolve("mysql")}}

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM _undakit_form_analytics_receipt`).WithArgs("tenant-a", sqlmock.AnyArg()).WillReturnError(&mysql.MySQLError{Number: 1213, Message: "deadlock"})
	mock.ExpectRollback()
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM _undakit_form_analytics_receipt`).WithArgs("tenant-a", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT IGNORE INTO _undakit_form_analytics_receipt`).WithArgs("tenant-a", "/feedback", sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`INSERT INTO _undakit_form_analytics_daily`).WithArgs("tenant-a", "/feedback", sqlmock.AnyArg(), "opened", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/v/forms/analytics?route=%2Ffeedback", strings.NewReader(`{"event":"opened","event_id":"stable-session-event-123456"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("site_db", database)
	ctx.Set("site_registry", reg)
	ctx.Set("site_name", "tenant-a")
	handler.HandlePublicFormAnalytics(ctx)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s; deadlock retry did not accept analytics event", recorder.Code, recorder.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestFormAnalyticsRejectsNonPublicOrDisallowedForm(t *testing.T) {
	reg := formTestRegistry()
	view := reg.Views.GetByRoute("/feedback")
	if publicAnalyticsView(reg, "/feedback") != view {
		t.Fatal("enabled public form should be accepted")
	}
	view.PublicAccess.Components = []string{"other"}
	if publicAnalyticsView(reg, "/feedback") != nil {
		t.Fatal("view that does not publish its form component should be rejected")
	}
	view.PublicAccess.Components = []string{"form"}
	view.PublicAccess.AllowMutations = false
	if publicAnalyticsView(reg, "/feedback") != nil {
		t.Fatal("read-only public view should not accept funnel events")
	}
}

func TestFormAnalyticsRangeAndEventHash(t *testing.T) {
	if _, _, err := formAnalyticsRange("2026-12-01", "2026-12-02"); err != nil {
		t.Fatalf("valid range rejected: %v", err)
	}
	for _, tc := range [][2]string{{"2026-12-03", "2026-12-02"}, {"not-a-date", "2026-12-02"}, {"2024-01-01", "2026-12-02"}} {
		if _, _, err := formAnalyticsRange(tc[0], tc[1]); err == nil {
			t.Errorf("range %v accepted", tc)
		}
	}
	opened := formAnalyticsEventHash("opened", "same-session-id")
	started := formAnalyticsEventHash("started", "same-session-id")
	if opened == started {
		t.Fatal("event type must distinguish receipts for a shared session id")
	}
	if opened != formAnalyticsEventHash("opened", "same-session-id") {
		t.Fatal("same event id and kind must deduplicate")
	}
}

func TestFormAnalyticsSummaryEnvelopeShape(t *testing.T) {
	body, err := json.Marshal(Response{Data: formAnalyticsSummary{Route: "/feedback", Opened: 3, Started: 2, Submitted: 1}})
	if err != nil || !strings.Contains(string(body), `"opened":3`) || !strings.Contains(string(body), `"submitted":1`) {
		t.Fatalf("analytics response envelope = %s, err=%v", body, err)
	}
}
