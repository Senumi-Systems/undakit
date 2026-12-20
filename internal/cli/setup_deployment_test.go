package cli

import (
	"testing"

	"github.com/senumi-systems/undakit-engine/internal/site"
)

func TestSetupCreateInputAssignsServedDeployment(t *testing.T) {
	for _, test := range []struct {
		name, local, management, cell, want string
		wantErr                             bool
	}{
		{name: "management deployment", management: "Deployment-Local", want: "deployment-local"},
		{name: "local deployment wins", local: "deploy-a", management: "deploy-b", want: "deploy-a"},
		{name: "legacy cell", cell: "cell-a", want: "cell-a"},
		{name: "unset keeps legacy default", want: ""},
		{name: "conflicting authorities", local: "deploy-a", cell: "cell-a", wantErr: true},
		{name: "invalid deployment", management: "bad id!", wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("UNDAKIT_ENGINE_LOCAL_DEPLOYMENT_ID", test.local)
			t.Setenv("UNDAKIT_ENGINE_DEPLOYMENT_ID", test.management)
			t.Setenv("UNDAKIT_ENGINE_CELL_ID", test.cell)
			input, err := setupCreateInput()
			if test.wantErr {
				if err == nil {
					t.Fatalf("setup input accepted %+v", test)
				}
				return
			}
			if err != nil {
				t.Fatal("setup input:", err)
			}
			if input.RuntimeCellID != test.want {
				t.Fatalf("RuntimeCellID = %q, want %q", input.RuntimeCellID, test.want)
			}
		})
	}
}

// undakit setup creates the tenant on the database type undakit serve uses, with the
// server and credentials of the platform DSN.
func TestSetupCreateInputUsesPlatformDatabaseType(t *testing.T) {
	for _, test := range []struct {
		name, dbType, dsn string
		want              site.Config
	}{
		{name: "postgres", dbType: "postgres", dsn: "postgres://undakit:secret@db.internal:6543/platform?sslmode=disable",
			want: site.Config{DBType: "postgres", DBHost: "db.internal", DBPort: 6543, DBUser: "undakit", DBPassword: "secret"}},
		{name: "postgres default port", dbType: "postgres", dsn: "postgres://undakit:secret@db.internal/platform",
			want: site.Config{DBType: "postgres", DBHost: "db.internal", DBPort: 5432, DBUser: "undakit", DBPassword: "secret"}},
		{name: "unset keeps mysql", dsn: "root:pw@tcp(10.0.0.5:3307)/platform",
			want: site.Config{DBType: "mysql", DBHost: "10.0.0.5", DBPort: 3307, DBUser: "root", DBPassword: "pw"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, key := range []string{"UNDAKIT_ENGINE_LOCAL_DEPLOYMENT_ID", "UNDAKIT_ENGINE_DEPLOYMENT_ID", "UNDAKIT_ENGINE_CELL_ID", "UNDAKIT_DB_HOST", "UNDAKIT_DB_PORT", "UNDAKIT_DB_USER", "UNDAKIT_DB_PASSWORD"} {
				t.Setenv(key, "")
			}
			t.Setenv("UNDAKIT_DB_TYPE", test.dbType)
			t.Setenv("DB_DSN", test.dsn)
			input, err := setupCreateInput()
			if err != nil {
				t.Fatal("setup input:", err)
			}
			got := input.ResolvedTenantConfig()
			if got.DBType != test.want.DBType || got.DBHost != test.want.DBHost || got.DBPort != test.want.DBPort || got.DBUser != test.want.DBUser || got.DBPassword != test.want.DBPassword {
				t.Fatalf("tenant = %s %s:%d %s/%s, want %+v", got.DBType, got.DBHost, got.DBPort, got.DBUser, got.DBPassword, test.want)
			}
		})
	}
}
