package script

import (
	"context"
	"testing"
)

// hasDocTypeProvider answers HasDocType from a fixed set of installed record types.
type hasDocTypeProvider struct {
	NoopProvider
	installed map[string]bool
}

func (p hasDocTypeProvider) HasDocType(name string) bool { return p.installed[name] }

// plainProvider implements only the document interface, without HasDocType.
type plainProvider struct{ NoopProvider }

func TestUndakitHasDocType(t *testing.T) {
	installed := hasDocTypeProvider{installed: map[string]bool{"Sale": true}}
	tests := []struct {
		name     string
		provider UndakitProvider
		expr     string
		want     any
	}{
		{name: "installed type", provider: installed, expr: `undakit.hasDocType("Sale")`, want: true},
		{name: "unknown type", provider: installed, expr: `undakit.hasDocType("No Such Type")`, want: false},
		{name: "provider without checker", provider: plainProvider{}, expr: `undakit.hasDocType("Sale")`, want: false},
		{name: "no provider", provider: nil, expr: `undakit.hasDocType("Sale")`, want: false},
	}
	runner := NewEmbeddedRunner(DefaultEmbeddedConfig())
	t.Cleanup(func() { _ = runner.Close() }) // test-only runner; Close errors cannot change the assertions
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result, err := runner.Execute(context.Background(), ExecuteRequest{
				Script:   "return {result: " + tc.expr + "};",
				Provider: tc.provider,
			})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if result.Result != tc.want {
				t.Fatalf("%s = %v, want %v", tc.expr, result.Result, tc.want)
			}
		})
	}
}

func TestUndakitHasDocTypeRequiresArgument(t *testing.T) {
	runner := NewEmbeddedRunner(DefaultEmbeddedConfig())
	t.Cleanup(func() { _ = runner.Close() }) // test-only runner; Close errors cannot change the assertions
	if _, err := runner.Execute(context.Background(), ExecuteRequest{Script: "undakit.hasDocType();"}); err == nil {
		t.Fatal("undakit.hasDocType() without argument returned no error")
	}
}

func TestValidateAcceptsHasDocType(t *testing.T) {
	runner := NewEmbeddedRunner(DefaultEmbeddedConfig())
	t.Cleanup(func() { _ = runner.Close() }) // test-only runner; Close errors cannot change the assertions
	if err := runner.Validate(`if (undakit.hasDocType("Sale")) { undakit.log.info("ok"); }`); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}
