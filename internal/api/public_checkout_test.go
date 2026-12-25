package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
)

func TestPublicCheckoutHandlersRejectUnscopedRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	reg := doctype.NewRegistry()
	h := NewHandler(reg, nil)
	router := gin.New()
	router.POST("/v/checkout", h.HandlePublicCheckoutStart)
	router.POST("/v/checkout/status", h.HandlePublicCheckoutStatus)

	start := httptest.NewRecorder()
	router.ServeHTTP(start, httptest.NewRequest(http.MethodPost, "/v/checkout", strings.NewReader(`{"route":"/missing","component_id":"c","action_id":"a","source_id":"x"}`)))
	if start.Code != http.StatusNotFound {
		t.Fatalf("unpublished checkout action status=%d body=%s", start.Code, start.Body.String())
	}
	status := httptest.NewRecorder()
	router.ServeHTTP(status, httptest.NewRequest(http.MethodPost, "/v/checkout/status", strings.NewReader(`{"capability":"short"}`)))
	if status.Code != http.StatusNotFound {
		t.Fatalf("invalid status capability status=%d body=%s", status.Code, status.Body.String())
	}
}

func TestPublicCheckoutRequiresExplicitPublicViewAction(t *testing.T) {
	reg := doctype.NewRegistry()
	view := &doctype.View{
		Name: "Checkout", Route: "/checkout", PublicAccess: &doctype.ViewPublicAccess{Enabled: true, Components: []string{"cart"}, AllowMutations: true},
		Components: []doctype.ViewComponent{{ID: "cart", SourceDocType: "Checkout Attempt", Actions: []doctype.ViewAction{{
			ID: "pay", Type: "create_transaction", Config: map[string]any{"public_checkout": map[string]any{
				"enabled": true, "source_doctype": "Checkout Attempt", "amount_field": "total", "contact_field": "phone",
				"provider": "mpesa", "payment_method_id": "method-1",
			}},
		}}}},
	}
	reg.Views.Register(view)
	if _, _, cfg, err := publicCheckoutAction(reg, "/checkout", "cart", "pay"); err != nil || !cfg.Enabled || cfg.Provider != "mpesa" {
		t.Fatalf("configured public action should resolve: cfg=%+v err=%v", cfg, err)
	}

	view.PublicAccess.AllowMutations = false
	if _, _, _, err := publicCheckoutAction(reg, "/checkout", "cart", "pay"); err == nil {
		t.Fatal("public checkout was allowed when view mutations were disabled")
	}
	view.PublicAccess.AllowMutations = true
	view.PublicAccess.Components = []string{"other"}
	if _, _, _, err := publicCheckoutAction(reg, "/checkout", "cart", "pay"); err == nil {
		t.Fatal("checkout action outside the public component allowlist was allowed")
	}
}

func TestPublicCheckoutRejectsUntrustedActionShape(t *testing.T) {
	reg := doctype.NewRegistry()
	view := &doctype.View{
		Name: "Checkout", Route: "/checkout", PublicAccess: &doctype.ViewPublicAccess{Enabled: true, Components: []string{"cart"}, AllowMutations: true},
		Components: []doctype.ViewComponent{{ID: "cart", SourceDocType: "Checkout Attempt", Actions: []doctype.ViewAction{{
			ID: "pay", Type: "call_script", Config: map[string]any{"public_checkout": map[string]any{
				"enabled": true, "source_doctype": "Checkout Attempt", "amount_field": "total", "contact_field": "phone",
				"provider": "mpesa", "payment_method_id": "method-1",
			}},
		}}}},
	}
	reg.Views.Register(view)
	if _, _, _, err := publicCheckoutAction(reg, "/checkout", "cart", "pay"); err == nil {
		t.Fatal("arbitrary script action was accepted as public checkout")
	}
	view.Components[0].Actions[0].Type = "create_transaction"
	view.Components[0].Actions[0].Config["public_checkout"] = map[string]any{
		"enabled": true, "source_doctype": "Checkout Attempt", "amount_field": "total", "contact_field": "phone",
		"provider": "mpesa", "payment_method_id": "method-1", "payment_method_field": "other",
	}
	if _, _, _, err := publicCheckoutAction(reg, "/checkout", "cart", "pay"); err == nil {
		t.Fatal("two payment method sources were accepted")
	}
}
