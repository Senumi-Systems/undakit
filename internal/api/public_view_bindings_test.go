package api

import (
	"testing"

	"github.com/senumi-systems/undakit-engine/internal/doctype"
)

func TestFilterPublicComponentBindingsKeepsPresentationConfigAndFiltersFields(t *testing.T) {
	dt := &doctype.DocType{
		Name: "Feedback",
		Fields: []doctype.Field{
			{Fieldname: "answers_json", Fieldtype: "JSON"},
			{Fieldname: "private_notes", Fieldtype: "Text", Hidden: true},
		},
		PublicAccess: &doctype.PublicAccess{Enabled: true, Fields: []string{"answers_json"}},
	}
	component := doctype.ViewComponent{
		Type: "public_form",
		Bindings: map[string]string{
			"fields":          "answers_json,private_notes",
			"questions":       `[{"id":"rating","type":"rating","label":"How was it?"}]`,
			"route":           "/feedback",
			"submit_endpoint": "https://collector.example/submit",
			"success_message": "Thank you",
			"unknown_binding": "private_notes",
		},
	}

	got := filterPublicComponentBindings(component, dt)
	if got["fields"] != "answers_json" {
		t.Fatalf("public field list = %q, want only answers_json", got["fields"])
	}
	for _, key := range []string{"questions", "route", "success_message"} {
		if got[key] != component.Bindings[key] {
			t.Errorf("presentation binding %q = %q, want %q", key, got[key], component.Bindings[key])
		}
	}
	if _, ok := got["unknown_binding"]; ok {
		t.Fatal("undeclared binding was exposed")
	}
	if _, ok := got["submit_endpoint"]; ok {
		t.Fatal("cross-origin submission endpoint was exposed")
	}
}

func TestFilterPublicComponentBindingsRemovesPrivateFieldBinding(t *testing.T) {
	dt := &doctype.DocType{
		Name:         "Feedback",
		Fields:       []doctype.Field{{Fieldname: "private_notes", Fieldtype: "Text", Hidden: true}},
		PublicAccess: &doctype.PublicAccess{Enabled: true, Fields: []string{}},
	}
	component := doctype.ViewComponent{Type: "calendar_view", Bindings: map[string]string{"title": "private_notes"}}
	if got := filterPublicComponentBindings(component, dt); len(got) != 0 {
		t.Fatalf("private field binding was exposed: %#v", got)
	}
}

func TestSameOriginPublicEndpoint(t *testing.T) {
	for _, endpoint := range []string{"/api/v?route=/feedback", "/api/forms/submit"} {
		if !isSameOriginPublicEndpoint(endpoint) {
			t.Errorf("same-origin endpoint %q rejected", endpoint)
		}
	}
	for _, endpoint := range []string{"https://example.test/submit", "//example.test/submit", "javascript:alert(1)", "/api/submit\r\nHost: evil.test"} {
		if isSameOriginPublicEndpoint(endpoint) {
			t.Errorf("unsafe endpoint %q accepted", endpoint)
		}
	}
}
