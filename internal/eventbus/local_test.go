package eventbus

import (
	"context"
	"testing"
	"time"

	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/eventstream"
)

func TestEnvelopeOp(t *testing.T) {
	tests := []struct {
		eventType string
		want      eventstream.EventOp
	}{
		{"undakit.sales_invoice.after_insert", eventstream.EventInsert},
		{"undakit.sales_invoice.after_delete", eventstream.EventDelete},
		{"undakit.sales_invoice.after_submit", eventstream.EventSubmit},
		{"undakit.sales_invoice.after_cancel", eventstream.EventCancel},
		{"undakit.sales_invoice.after_save", eventstream.EventUpdate},
		{"undakit.sales_invoice.unknown", eventstream.EventUpdate},
	}
	for _, tt := range tests {
		if got := envelopeOp(tt.eventType); got != tt.want {
			t.Errorf("envelopeOp(%q) = %q, want %q", tt.eventType, got, tt.want)
		}
	}
}

func TestLocalProviderPublish(t *testing.T) {
	bus := NewChannelBus(10, 0)
	defer bus.Close()

	provider := NewLocalProvider(bus)

	now := time.Now().UTC()
	err := provider.Publish(context.Background(), contract.EventEnvelope{
		ID:            contract.NewEventID(),
		Type:          "undakit.customer.after_insert",
		Version:       1,
		Source:        "undakit.kernel",
		Site:          "test.local",
		AggregateType: "Customer",
		AggregateID:   "CUST-0001",
		OccurredAt:    now,
		Data:          contract.MustEncodeData(map[string]any{"data": map[string]any{"name": "A"}, "old_data": nil}),
	})
	if err != nil {
		t.Fatalf("Publish returned error: %v", err)
	}
	// WAL-first durability means zero dropped.
	if d := bus.Dropped(); d != 0 {
		t.Errorf("dropped = %d, want 0", d)
	}
}

type capturingBus struct {
	eventstream.Bus
	published []eventstream.ChangeEvent
}

func (b *capturingBus) Publish(event eventstream.ChangeEvent) error {
	b.published = append(b.published, event)
	return nil
}

func TestLocalProviderPublishCarriesBusinessScope(t *testing.T) {
	bus := &capturingBus{}
	scope := contract.BusinessScope{TenantID: "tenant-a", Kind: contract.ScopeKindLegalEntity, LegalEntityID: "le-nairobi"}
	err := NewLocalProvider(bus).Publish(context.Background(), contract.EventEnvelope{
		ID:            contract.NewEventID(),
		Type:          "undakit.sale.after_insert",
		Version:       1,
		Source:        "undakit.kernel",
		Site:          "tenant-a",
		BusinessScope: scope,
		AggregateType: "Sale",
		AggregateID:   "SALE-0001",
		OccurredAt:    time.Now().UTC(),
		Data:          contract.MustEncodeData(map[string]any{"data": map[string]any{"name": "SALE-0001"}}),
	})
	if err != nil {
		t.Fatalf("Publish returned error: %v", err)
	}
	if len(bus.published) != 1 {
		t.Fatalf("published %d change events, want 1", len(bus.published))
	}
	if got := bus.published[0].BusinessScope; got != scope {
		t.Fatalf("change event scope = %#v, want %#v", got, scope)
	}
}
