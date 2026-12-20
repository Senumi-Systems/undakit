package script

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// This file is the parity contract for undakit.* behaviour: it runs scripts through Execute and
// asserts only observable results, so a different JS engine must pass it unchanged.

func runUndakit(t *testing.T, ctx context.Context, req ExecuteRequest) (*ExecuteResult, error) {
	t.Helper()
	runner := NewEmbeddedRunner(DefaultEmbeddedConfig())
	t.Cleanup(func() { _ = runner.Close() }) // test-only runner; Close errors cannot change the assertions
	return runner.Execute(ctx, req)
}

// largeText is a 40 KiB document text field.
var largeText = strings.Repeat("x", 40<<10)

func TestUndakitAPIBehaviour(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name    string
		prov    *fakeUndakitProvider
		script  string
		want    any
		wantErr string
	}{
		{name: "getDoc found", prov: &fakeUndakitProvider{doc: map[string]any{"name": "S1"}},
			script: `return {result: undakit.getDoc("Sale", "S1").name};`, want: "S1"},
		// #879: a document string over 2 KiB trapped the QuickJS runtime while the shim parsed it.
		{name: "getDoc large text field", prov: &fakeUndakitProvider{doc: map[string]any{"notes": largeText}},
			script: `return {result: undakit.getDoc("Sale", "S1").notes === "x".repeat(40960)};`, want: true},
		{name: "getList large text fields", prov: &fakeUndakitProvider{docs: []map[string]any{{"notes": largeText}, {"notes": largeText}}},
			script: `return {result: undakit.getList("Sale").map(d => d.notes.length).join()};`, want: "40960,40960"},
		{name: "getDoc arity", prov: &fakeUndakitProvider{},
			script: `undakit.getDoc("Sale");`, wantErr: "undakit.getDoc requires 2 arguments: doctype, name"},
		{name: "getDoc provider error", prov: &fakeUndakitProvider{readErr: errors.New("boom")},
			script: `undakit.getDoc("Sale", "S1");`, wantErr: `undakit.getDoc("Sale", "S1") failed: boom`},
		{name: "getList length", prov: &fakeUndakitProvider{docs: []map[string]any{{"name": "A"}, {"name": "B"}}},
			script: `return {result: undakit.getList("Sale").length};`, want: int64(2)},
		{name: "getList arity", prov: &fakeUndakitProvider{},
			script: `undakit.getList();`, wantErr: "undakit.getList requires at least 1 argument: doctype"},
		{name: "getList provider error", prov: &fakeUndakitProvider{readErr: boom},
			script: `undakit.getList("Sale");`, wantErr: `undakit.getList("Sale") failed: boom`},
		{name: "hasDocType installed", prov: &fakeUndakitProvider{installed: map[string]bool{"Sale": true}},
			script: `return {result: undakit.hasDocType("Sale")};`, want: true},
		{name: "hasDocType arity", prov: &fakeUndakitProvider{},
			script: `undakit.hasDocType();`, wantErr: "undakit.hasDocType requires 1 argument: doctype"},
		{name: "saveDoc returns doc", prov: &fakeUndakitProvider{},
			script: `return {result: undakit.saveDoc("Sale", {name: "S1", total: 2}).name};`, want: "S1"},
		{name: "saveDoc non-object", prov: &fakeUndakitProvider{},
			script: `undakit.saveDoc("Sale", 1);`, wantErr: "undakit.saveDoc: second argument must be an object"},
		{name: "saveDoc arity", prov: &fakeUndakitProvider{},
			script: `undakit.saveDoc("Sale");`, wantErr: "undakit.saveDoc requires 2 arguments: doctype, doc"},
		{name: "saveDoc provider error", prov: &fakeUndakitProvider{writeErr: boom},
			script: `undakit.saveDoc("Sale", {name: "S1"});`, wantErr: `undakit.saveDoc("Sale") error: boom`},
		{name: "createDoc returns created", prov: &fakeUndakitProvider{created: map[string]any{"name": "S2"}},
			script: `return {result: undakit.createDoc("Sale", {total: 1}).name};`, want: "S2"},
		{name: "createDoc arity", prov: &fakeUndakitProvider{},
			script: `undakit.createDoc("Sale");`, wantErr: "undakit.createDoc requires 2 arguments: doctype, doc"},
		{name: "createDoc non-object", prov: &fakeUndakitProvider{},
			script: `undakit.createDoc("Sale", "x");`, wantErr: "undakit.createDoc: second argument must be an object"},
		{name: "createDoc provider error", prov: &fakeUndakitProvider{writeErr: boom},
			script: `undakit.createDoc("Sale", {});`, wantErr: `undakit.createDoc("Sale") error: boom`},
		{name: "deleteDoc ok", prov: &fakeUndakitProvider{},
			script: `undakit.deleteDoc("Sale", "S1"); return {result: "done"};`, want: "done"},
		{name: "deleteDoc arity", prov: &fakeUndakitProvider{},
			script: `undakit.deleteDoc("Sale");`, wantErr: "undakit.deleteDoc requires 2 arguments: doctype, name"},
		{name: "deleteDoc provider error", prov: &fakeUndakitProvider{writeErr: boom},
			script: `undakit.deleteDoc("Sale", "S1");`, wantErr: `undakit.deleteDoc("Sale", "S1") error: boom`},
		{name: "secrets.get value", prov: &fakeUndakitProvider{secret: "sk-1"},
			script: `return {result: undakit.secrets.get("api_key")};`, want: "sk-1"},
		{name: "secrets.get error is null", prov: &fakeUndakitProvider{secretErr: boom},
			script: `return {result: undakit.secrets.get("api_key") === null};`, want: true},
		{name: "secrets.get arity", prov: &fakeUndakitProvider{},
			script: `undakit.secrets.get();`, wantErr: "undakit.secrets.get requires 1 argument: key"},
		{name: "http.fetch status and ok", prov: &fakeUndakitProvider{httpResp: &HTTPResponse{Status: 201, StatusText: "Created", Body: []byte(`{"a":1}`)}},
			script: `var r = undakit.http.fetch("https://example.test", {}); return {result: [r.status, r.ok, r.statusText, r.body].join("|")};`,
			want:   "201|true|Created|{\"a\":1}"},
		{name: "http.fetch json", prov: &fakeUndakitProvider{httpResp: &HTTPResponse{Status: 200, Body: []byte(`{"a":1}`)}},
			script: `return {result: undakit.http.fetch("https://example.test", {}).json().a};`, want: int64(1)},
		{name: "http.fetch not ok", prov: &fakeUndakitProvider{httpResp: &HTTPResponse{Status: 404}},
			script: `return {result: undakit.http.fetch("https://example.test", {}).ok};`, want: false},
		{name: "http.fetch provider error", prov: &fakeUndakitProvider{httpErr: boom},
			script: `undakit.http.fetch("https://example.test", {});`, wantErr: "undakit.http.fetch error: boom"},
		{name: "http.fetch arity", prov: &fakeUndakitProvider{},
			script: `undakit.http.fetch("https://example.test");`, wantErr: "undakit.http.fetch requires 2 arguments: url, options"},
		{name: "http.fetch options not object", prov: &fakeUndakitProvider{},
			script: `undakit.http.fetch("https://example.test", 1);`, wantErr: "undakit.http.fetch: second argument must be an options object"},
		{name: "context fields", prov: &fakeUndakitProvider{},
			script: `return {result: [undakit.context.user, undakit.context.site, undakit.context.doctype, undakit.context.event, undakit.context.userRoles.length].join("|")};`,
			want:   "alice@example.test|acme.local|Sale|before_save|2"},
		{name: "now is a Date constructor", prov: &fakeUndakitProvider{},
			script: `return {result: typeof undakit.now()};`, want: "function"},
		{name: "event oldDoc", prov: &fakeUndakitProvider{},
			script: `return {result: event.oldDoc.name};`, want: "S0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result, err := runUndakit(t, context.Background(), ExecuteRequest{
				Script:      tc.script,
				DocType:     "Sale",
				Event:       EventBeforeSave,
				User:        "alice@example.test",
				UserRoles:   []string{"Sales", "Accounts"},
				Site:        "acme.local",
				Document:    map[string]any{"name": "S1"},
				OldDocument: map[string]any{"name": "S0"},
				Provider:    tc.prov,
			})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if !reflect.DeepEqual(result.Result, tc.want) {
				t.Fatalf("Result = %#v, want %#v", result.Result, tc.want)
			}
		})
	}
}

func TestUndakitAPILogLevels(t *testing.T) {
	result, err := runUndakit(t, context.Background(), ExecuteRequest{
		Script: `undakit.log.debug("d"); undakit.log.info("i"); undakit.log.warn("w"); undakit.log.error("e"); undakit.log.info();`,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	want := []LogEntry{{Level: "debug", Message: "d"}, {Level: "info", Message: "i"}, {Level: "warn", Message: "w"}, {Level: "error", Message: "e"}, {Level: "info", Message: ""}}
	if !reflect.DeepEqual(result.Logs, want) {
		t.Fatalf("Logs = %+v, want %+v", result.Logs, want)
	}
}

func TestUndakitAPIReturnedDocIsModification(t *testing.T) {
	result, err := runUndakit(t, context.Background(), ExecuteRequest{
		Script: `return {doc: {name: "S1", total: 5}, result: "ok"};`,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !result.Modified || result.Document["name"] != "S1" || result.Result != "ok" {
		t.Fatalf("result = %+v, want modified doc S1 with result ok", result)
	}
}

func TestUndakitAPIListArgumentsReachProvider(t *testing.T) {
	prov := &fakeUndakitProvider{}
	_, err := runUndakit(t, context.Background(), ExecuteRequest{
		Script:   `undakit.getList("Sale", {filters: {status: "open"}, orderBy: "name", limit: 5, offset: 2});`,
		Provider: prov,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !reflect.DeepEqual(prov.gotFilters, map[string]any{"status": "open"}) || prov.gotOrderBy != "name" || prov.gotLimit != 5 || prov.gotOffset != 2 {
		t.Fatalf("provider got filters=%v orderBy=%q limit=%d offset=%d", prov.gotFilters, prov.gotOrderBy, prov.gotLimit, prov.gotOffset)
	}
}

func TestUndakitAPIWritesUseRunUser(t *testing.T) {
	prov := &fakeUndakitProvider{}
	_, err := runUndakit(t, context.Background(), ExecuteRequest{
		Script:   `undakit.saveDoc("Sale", {name: "S1"}); undakit.deleteDoc("Sale", "S2");`,
		User:     "alice@example.test",
		Provider: prov,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if prov.savedBy != "alice@example.test" || prov.deletedName != "Sale/S2" {
		t.Fatalf("savedBy=%q deleted=%q", prov.savedBy, prov.deletedName)
	}
}

func TestUndakitAPIPreviewRefusesFetch(t *testing.T) {
	_, err := runUndakit(t, WithPreview(context.Background()), ExecuteRequest{
		Script:   `undakit.http.fetch("https://example.test", {});`,
		Provider: &fakeUndakitProvider{httpResp: &HTTPResponse{Status: 200}},
	})
	if err == nil || !strings.Contains(err.Error(), "undakit.http.fetch error: undakit.http.fetch is not allowed while the change is being previewed") {
		t.Fatalf("error = %v, want preview refusal", err)
	}
}
