package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/internal/email"
)

func TestEmailProviderStatusDoesNotExposeCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/system/email/provider", nil)
	ctx.Set("site_name", "tenant-a")
	ctx.Set("site_runtime_services", SiteRuntimeService{Mailer: email.NewSender(&email.Config{Host: "smtp.example.test", Username: "sender", Password: "hidden"})})
	handler.HandleEmailProviderStatus(ctx)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"configured":true`) || strings.Contains(recorder.Body.String(), "smtp.example.test") || strings.Contains(recorder.Body.String(), "hidden") {
		t.Fatalf("status response leaked config or was incomplete: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestEmailProviderTestRequiresConfiguredSMTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/system/email/test", nil)
	ctx.Set("site_name", "tenant-a")
	ctx.Set("site_runtime_services", SiteRuntimeService{Mailer: email.NewSender(&email.Config{})})
	handler.HandleEmailProviderTest(ctx)
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "email.not_configured") {
		t.Fatalf("unconfigured mailer was not blocked: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestEmailProviderTestUsesAuthenticatedAccountEmail(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/system/email/test", nil)
	ctx.Set("site_name", "tenant-a")
	ctx.Set("site_runtime_services", SiteRuntimeService{Mailer: email.NewSender(&email.Config{Host: "smtp.example.test", Port: 25, TLSMode: "plain", From: "noreply@example.test"})})
	ctx.Set("user_email", "attacker@example.test")
	handler.HandleEmailProviderTest(ctx)
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "email.recipient_missing") {
		t.Fatalf("test message accepted an untrusted recipient: %d %s", recorder.Code, recorder.Body.String())
	}
}
