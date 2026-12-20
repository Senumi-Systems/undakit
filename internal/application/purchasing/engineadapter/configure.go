// Package engineadapter wires the purchasing domain into Engine's generic
// tenant-service extension points. Business policy and transition names stay
// owned by purchasing; Engine only receives validated interfaces and maps.
package engineadapter

import (
	"database/sql"

	"github.com/senumi-systems/undakit-engine/internal/application/process"
	"github.com/senumi-systems/undakit-engine/internal/application/purchasing"
	purchasingsql "github.com/senumi-systems/undakit-engine/internal/application/purchasing/sqlstore"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/engine"
	"github.com/senumi-systems/undakit-engine/internal/policy"
	"github.com/senumi-systems/undakit-engine/internal/requests"
	workflowstore "github.com/senumi-systems/undakit-engine/internal/workflow/sqlstore"
)

// Configure registers the purchasing request policy and its local workflow
// transition mapping in the host's Engine configuration.
func Configure(config *engine.Config) {
	if config == nil {
		return
	}
	config.RequestAuthorizer = func(database *sql.DB, dialect db.Dialect, registry *doctype.Registry, direct requests.Authorizer) (requests.Authorizer, error) {
		store, err := purchasingsql.New(database, dialect)
		if err != nil {
			return nil, err
		}
		policies, err := workflowstore.NewDefinitionStore(database, dialect)
		if err != nil {
			return nil, err
		}
		return purchasing.NewRequestAuthorizer(direct, store, registry, policies)
	}
	config.WorkflowApprovals = map[string]process.WorkflowApproval{
		purchasing.ApprovalPolicyID: {SubjectKind: purchasing.PurchaseRequest, Action: purchasing.ApprovalAction, RejectAction: "Reject"},
	}
	if config.Workflow != nil {
		config.Workflow.ServiceGrants = append(config.Workflow.ServiceGrants,
			policy.Grant{Resource: purchasing.PurchaseRequest, Operation: "read"},
			policy.Grant{Resource: purchasing.WorkflowApprovalSubmitGrant, Operation: "submit"},
		)
	}
}
