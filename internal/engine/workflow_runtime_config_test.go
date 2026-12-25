package engine

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/dbaccess"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/kernel"
	knet "github.com/senumi-systems/undakit-engine/internal/net"
)

func TestSelfHostedWorkflowConfigIsDomainNeutral(t *testing.T) {
	cfg := SelfHostedWorkflowConfig()
	if cfg == nil || cfg.Schemas == nil || cfg.Waits == nil || cfg.Evaluator == nil {
		t.Fatal("self-hosted workflow config is incomplete")
	}
	if len(cfg.Registrations) != 0 || len(cfg.LocalBuilders) != 0 {
		t.Fatalf("self-hosted baseline unexpectedly registers actions: registrations=%d builders=%d", len(cfg.Registrations), len(cfg.LocalBuilders))
	}
	if len(cfg.ServiceGrants) != 0 {
		t.Fatalf("domain-neutral workflow baseline must not contain business grants: %+v", cfg.ServiceGrants)
	}
	if cfg.Schemas.Registered(contract.SchemaRef{ID: "unregistered", Version: 1}) {
		t.Fatal("self-hosted workflow accepted an unregistered payload schema")
	}
	for _, field := range []string{"intent_id", "source_doctype", "source_id", "state"} {
		if !cfg.Waits.RegisteredCorrelationField("undakit.payment.outcome", field) {
			t.Errorf("self-hosted workflow rejected payment outcome correlation field %q", field)
		}
	}
	for _, tc := range []struct{ event, field string }{
		{"undakit.payment.outcome", "contact"},
		{"invoice.paid", "invoice_id"},
	} {
		if cfg.Waits.RegisteredCorrelationField(tc.event, tc.field) {
			t.Errorf("self-hosted workflow accepted unrelated correlation field %s.%s", tc.event, tc.field)
		}
	}
}

func TestTenantWorkflowSchemasRecognizesEmailOption(t *testing.T) {
	registry := doctype.NewRegistry()
	registry.Register(&doctype.DocType{Name: "Contact", Fields: []doctype.Field{{Fieldname: "email", Fieldtype: "Data", Options: "Email"}}})
	schemas := tenantWorkflowSchemas{registry: registry}
	if fieldType, ok := schemas.RecordFieldType("Contact", "email"); !ok || fieldType != "Email" {
		t.Fatalf("email field type = %q, found=%t", fieldType, ok)
	}
}

func TestConfigureTenantWorkflowRequiresItsDependencies(t *testing.T) {
	loaded := &knet.LoadedSite{DB: new(sql.DB)}
	admission, err := dbaccess.NewAdmission(1, 1, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	complete := tenantWorkflowDeps{dialect: &db.MySQLDialect{}, admission: admission, domainKernel: kernel.New(&db.MySQLDialect{}, nil)}
	tests := []struct {
		name   string
		loaded *knet.LoadedSite
		deps   func(tenantWorkflowDeps) tenantWorkflowDeps
	}{
		{"no runtime", nil, func(d tenantWorkflowDeps) tenantWorkflowDeps { return d }},
		{"no dialect", loaded, func(d tenantWorkflowDeps) tenantWorkflowDeps { d.dialect = nil; return d }},
		{"no admission", loaded, func(d tenantWorkflowDeps) tenantWorkflowDeps { d.admission = nil; return d }},
		{"no domain kernel", loaded, func(d tenantWorkflowDeps) tenantWorkflowDeps { d.domainKernel = nil; return d }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			worker, definitions, instances, _, err := configureTenantWorkflow(context.Background(), nil, tt.loaded, tt.deps(complete))
			if err == nil || worker != nil || definitions != nil || instances != nil {
				t.Fatalf("configureTenantWorkflow = (%v, %v, %v, %v), want an error and no services", worker, definitions, instances, err)
			}
		})
	}
}
