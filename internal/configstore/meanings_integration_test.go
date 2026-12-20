//go:build integration

package configstore_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/senumi-systems/undakit-engine/internal/configstore"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/disposabledb"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/site"
)

func TestDeclaredMeaningsRoundTripAcrossDialects(t *testing.T) {
	for _, tc := range []struct{ driver, env string }{
		{"mysql", "UNDAKIT_CONFIG_DISPOSABLE_MYSQL_DSN"},
		{"postgres", "UNDAKIT_CONFIG_DISPOSABLE_POSTGRES_DSN"},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(tc.env))
			if dsn == "" {
				t.Skipf("set %s to a disposable database", tc.env)
			}
			database := disposabledb.Open(t, tc.driver, dsn).DB
			dialect := db.Resolve(tc.driver)
			if err := site.BootstrapSystemTables(context.Background(), database, dialect); err != nil {
				t.Fatal(err)
			}
			dt := &doctype.DocType{Name: "Ticket", Module: "Desk", StatusField: "state", TotalField: "amount", Fields: []doctype.Field{
				{Fieldname: "state", Fieldtype: "Select", Options: "Open\nClosed", OptionMeanings: map[string]doctype.StatusMeaning{"Open": doctype.MeaningStart, "Closed": doctype.MeaningDone}},
				{Fieldname: "amount", Fieldtype: "Currency"},
			}}
			store := configstore.NewStore(database, dialect)
			tx, err := database.Begin()
			if err != nil {
				t.Fatal(err)
			}
			if err = store.SaveDocTypeTx(tx, dt, "desk.test"); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
			loaded, err := store.LoadAll("desk.test")
			if err != nil || len(loaded) != 1 {
				t.Fatalf("load = %v, %v", loaded, err)
			}
			got := loaded[0]
			if got.StatusField != "state" || got.TotalField != "amount" || got.GetField("state").OptionMeanings["Closed"] != doctype.MeaningDone || got.GetField("amount").OptionMeanings != nil {
				t.Fatalf("declared meanings did not round-trip: %+v", got)
			}
		})
	}
}
