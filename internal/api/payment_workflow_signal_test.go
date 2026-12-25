package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/payment"
	"github.com/senumi-systems/undakit-engine/internal/workflow"
)

type captureWorkflowSignals struct {
	signals []workflow.Signal
	err     error
}

func (s *captureWorkflowSignals) AcceptSignal(_ context.Context, signal workflow.Signal) (uint32, error) {
	s.signals = append(s.signals, signal)
	return 1, s.err
}
func (*captureWorkflowSignals) ResumeEventSignals(context.Context, contract.TenantID, uint16) (uint16, error) {
	return 0, nil
}

func TestPaymentWorkflowOutcomeSignalIsTerminalStableAndTenantScoped(t *testing.T) {
	gin.SetMode(gin.TestMode)
	signals := &captureWorkflowSignals{}
	services := NewSiteRuntimeServices()
	services.Replace("shop.example", SiteRuntimeService{WorkflowSignals: signals})
	handler := &Handler{RuntimeServices: services}
	ctx, _ := gin.CreateTestContext(nil)
	ctx.Request = httptest.NewRequest("POST", "/webhooks", nil)
	ctx.Set("site_name", "shop.example")
	ctx.Set("site_id", "site-123")
	intent := payment.Intent{ID: "pi-123", Provider: "daraja", State: payment.StateConfirmed,
		Amount: decimal.NewFromInt(35), Currency: "KES", SourceDoctype: "Sale", SourceID: "S-1",
		ProviderReference: "RCP-1", UpdatedAt: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)}
	if err := handler.acceptPaymentWorkflowOutcome(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if err := handler.acceptPaymentWorkflowOutcome(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if len(signals.signals) != 2 {
		t.Fatalf("accepted signals=%d, want 2 retries", len(signals.signals))
	}
	first, second := signals.signals[0], signals.signals[1]
	if first.Tenant != "site-123" || first.Event.BusinessScope.TenantID != first.Tenant {
		t.Fatalf("signal not tenant scoped: %+v", first)
	}
	if first.Event.Type != "undakit.payment.outcome" || first.Event.AggregateType != "payment_intent" || first.Event.AggregateID != intent.ID {
		t.Fatalf("unexpected event identity: %+v", first.Event)
	}
	if first.Event.ID != second.Event.ID {
		t.Fatalf("retry event IDs differ: %q != %q", first.Event.ID, second.Event.ID)
	}
	var data map[string]any
	if err := json.Unmarshal(first.Event.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["intent_id"] != intent.ID || data["source_id"] != "S-1" || data["state"] != "confirmed" {
		t.Fatalf("unexpected payment outcome data: %#v", data)
	}
	intent.State = payment.StatePending
	if err := handler.acceptPaymentWorkflowOutcome(ctx, intent); err != nil || len(signals.signals) != 2 {
		t.Fatalf("nonterminal signal accepted: count=%d err=%v", len(signals.signals), err)
	}
}

func TestPaymentWorkflowOutcomeSignalReturnsStoreFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	want := errors.New("database unavailable")
	signals := &captureWorkflowSignals{err: want}
	services := NewSiteRuntimeServices()
	services.Replace("shop.example", SiteRuntimeService{WorkflowSignals: signals})
	ctx, _ := gin.CreateTestContext(nil)
	ctx.Request = httptest.NewRequest("POST", "/webhooks", nil)
	ctx.Set("site_name", "shop.example")
	ctx.Set("site_id", "site-123")
	err := (&Handler{RuntimeServices: services}).acceptPaymentWorkflowOutcome(ctx, payment.Intent{ID: "pi-123", State: payment.StateFailed, UpdatedAt: time.Now().UTC()})
	if !errors.Is(err, want) {
		t.Fatalf("signal error=%v, want %v", err, want)
	}
}
