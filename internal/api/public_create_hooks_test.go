package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/orm"
	"github.com/senumi-systems/undakit-engine/internal/outbox"
	"github.com/senumi-systems/undakit-engine/internal/schema"
	"github.com/senumi-systems/undakit-engine/internal/script"
	"github.com/senumi-systems/undakit-engine/internal/site"
)

// Exercise route composition as well as the public mutation. Calling the handler
// directly would miss a runner dropped between the router and the tenant store.
func TestPublicCreateRunsTenantBeforeInsert(t *testing.T) {
	const tenant = "public-hooks"
	database, err := sql.Open("sqlite3", t.TempDir()+"/public.db?_synchronous=OFF")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	dialect := db.Resolve("libsql")
	if err := site.BootstrapSystemTables(t.Context(), database, dialect); err != nil {
		t.Fatal(err)
	}
	reg := doctype.NewRegistry()
	reg.Register(&doctype.DocType{
		Name: "TestDoc",
		Fields: []doctype.Field{
			{Fieldname: "title", Fieldtype: "Data", Reqd: true},
			{Fieldname: "amount", Fieldtype: "Currency", Reqd: true},
		},
		PublicAccess: &doctype.PublicAccess{
			Enabled: true, AllowCreate: true,
			Fields: []string{"title"}, CreateFields: []string{"title", "amount"},
		},
	})
	if err := schema.MigrateSiteFromRegistry(database, tenant, reg, dialect); err != nil {
		t.Fatal(err)
	}
	store := &script.Store{DB: database, Dialect: dialect}
	if err := store.Insert(script.Record{
		Site: tenant, Name: "derive-fields", ScriptType: script.TypeDocEvent,
		DocType: "TestDoc", Event: script.EventBeforeInsert, IsActive: true,
		Script: `var doc = __undakit_event__.doc;
			if (undakit.getList("TestDoc", {orderBy: "name asc", limit: 1}).length) throw new Error("duplicate");
			doc.title = "verified-" + doc.name;
			doc.amount = 42;
			return {doc: doc};`,
	}); err != nil {
		t.Fatal(err)
	}
	runner := script.NewEmbeddedRunner(script.DefaultEmbeddedConfig())
	defer runner.Close()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("site_name", tenant)
		c.Set("site_db", database)
		c.Set("site_db_type", "libsql")
		c.Set("site_registry", reg)
		c.Set("site_runtime_services", SiteRuntimeService{ScriptStore: store, Outbox: outbox.NewSQLWriter(dialect)})
	})
	tx := &orm.TxManager{DB: database, Registry: reg, Dialect: dialect}
	RegisterPublicRoutesOnGroupWithRuntimeServices(router.Group("/api/v1"), reg, tx, nil, nil, runner)
	for range 2 {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/public/resource/TestDoc", strings.NewReader(`{"title":"pending","amount":0}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "public-hook-1")
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("public create returned %d: %s", rec.Code, rec.Body.String())
		}
		var response struct{ Data map[string]any }
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		var name, title string
		var amount float64
		if err := database.QueryRow("SELECT name, title, amount FROM tabTestDoc").Scan(&name, &title, &amount); err != nil {
			t.Fatal(err)
		}
		if name == "" || title != "verified-"+name || amount != 42 || response.Data["title"] != title || len(response.Data) != 1 {
			t.Fatalf("expected only derived title in response and both derived fields in storage, got %#v, row=(%q, %q, %v)", response.Data, name, title, amount)
		}
	}
}
