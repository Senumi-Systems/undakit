package kernel

import (
	"encoding/json"

	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/policy"
)

// validateContext enforces fail-closed identity: no site or no authenticated
// principal means no execution. A mismatch between the executing site and the
// actor's home site is a cross-tenant attempt and is rejected.
func (k *Kernel) validateContext(op Operation) *contract.Error {
	if op.Context.Site == "" {
		return ErrNoSite
	}
	if !op.Context.Actor.Authenticated() {
		return ErrUnauthenticated
	}
	if op.Context.Actor.Site != "" && op.Context.Actor.Site != op.Context.Site {
		return ErrPermission
	}
	return nil
}

// authorize evaluates the site registry's permission matrix identically for
// every source. AI/MCP actors carry resolved human subjects; the gate never
// special-cases them (authorization parity, KERNEL-004 / SEC-003).
func authorize(reg *doctype.Registry, op Operation, def CommandDefinition) *contract.Error {
	if reg == nil {
		return ErrPermission
	}
	doctypeName := payloadDoctype(op.Payload)
	if doctypeName == "" {
		return contract.NewError(contract.CodeValidationFailed, "payload missing doctype")
	}
	if resolved := reg.Get(doctypeName); resolved != nil {
		doctypeName = resolved.Name
		if resolved.AppendOnly && op.Command != CommandRecordCreate && op.Command != CommandPublicRecordCreate && op.Command != CommandRecordMutateBundle {
			return contract.NewError(contract.CodeValidationFailed, "append-only records cannot be changed")
		}
	}
	if op.Command == CommandPublicRecordCreate {
		if op.Context.Actor.PrincipalType != contract.PrincipalPublic {
			return ErrPermission
		}
		var payload RecordCreatePayload
		if json.Unmarshal(op.Payload, &payload) != nil || payload.Doctype != doctypeName {
			return contract.NewError(contract.CodeValidationFailed, "invalid public record creation payload")
		}
		target := reg.Get(doctypeName)
		if target == nil || target.PublicAccess == nil || !target.PublicAccess.Enabled || !target.PublicAccess.AllowCreate || target.BusinessScopePolicy == contract.ScopeEntityOwned {
			return ErrPermission
		}
		if err := target.ValidatePublicAccess(); err != nil {
			return contract.NewError(contract.CodeValidationFailed, "public record creation is misconfigured")
		}
		if payload.PublicRoute != "" {
			if reg.Views == nil {
				return ErrPermission
			}
			view := reg.Views.GetByRoute(payload.PublicRoute)
			if view == nil || view.PublicAccess == nil || !view.PublicAccess.Enabled || !view.PublicAccess.AllowMutations || view.SourceDocType != doctypeName || !viewPublishesPublicForm(view.Components, view.PublicAccess) {
				return ErrPermission
			}
		}
		return nil
	}
	if op.Command == CommandWorkflowStatusTransition {
		return authorizeWorkflowStatusTransition(op, reg.Get(doctypeName))
	}
	permission, err := bundleAuthorizationPermission(op, reg, doctypeName, def.AuthorizesWith)
	if err != nil {
		return err
	}
	target := reg.Get(doctypeName)
	if op.lifecycleEffectAuthorized(target) {
		return nil
	}
	_, err = decideOperationResource(op, reg, target, permission)
	return err
}

func viewPublishesPublicForm(components []doctype.ViewComponent, access *doctype.ViewPublicAccess) bool {
	for _, component := range components {
		if component.Type == "public_form" && access.AllowsComponent(component.ID) {
			return true
		}
		if viewPublishesPublicForm(component.Components, access) {
			return true
		}
	}
	return false
}

// bundleAuthorizationPermission returns the permission a command is authorized by. A
// record.mutate_bundle takes it from its first record, after a submit check when that
// record also transitions; every other command keeps the command's own permission.
func bundleAuthorizationPermission(op Operation, reg *doctype.Registry, doctypeName, permission string) (string, *contract.Error) {
	var bundle RecordMutationBundlePayload
	if op.Command == CommandRecordMutateBundle && json.Unmarshal(op.Payload, &bundle) == nil && len(bundle.Records) > 0 {
		first := bundle.Records[0]
		permission = first.Operation
		if permission == "" {
			permission = "create"
		}
		if permission == "update" && first.TransitionAction != "" {
			if _, err := decideOperationResource(op, reg, reg.Get(doctypeName), "submit"); err != nil {
				return "", err
			}
		}
	}
	return permission, nil
}

// lifecycleEffectAuthorized reports whether a lifecycle script's create or update of target
// is authorized by the source record's permission rather than the target's role matrix
// (see OperationContext.lifecycleEffect). Entity-owned targets never get this elevation.
func (op Operation) lifecycleEffectAuthorized(target *doctype.DocType) bool {
	if !op.Context.lifecycleEffect || target == nil || target.BusinessScopePolicy == contract.ScopeEntityOwned {
		return false
	}
	return op.Command == CommandRecordCreate || op.Command == CommandRecordUpdate
}

func decideOperationResource(op Operation, reg *doctype.Registry, dt *doctype.DocType, operation string) (policy.Decision, *contract.Error) {
	if dt == nil {
		return policy.Decision{}, contract.NewError(contract.CodeNotFound, "resource not found")
	}
	return policy.DecideForBusinessScope(op.Context.Execution, reg, dt.Name, operation, op.Context.BusinessScope, dt.BusinessScopePolicy == contract.ScopeEntityOwned)
}

// authorizeWorkflowStatusTransition is an internal worker command. Its grant
// is issued only to the registered workflow action, never inherited from a
// human's DocType role or an HTTP/API request. Entity-owned records require an
// exact business-scope grant. Owner-only grants are rejected here because the
// generic authorization stage has not loaded the record owner yet.
func authorizeWorkflowStatusTransition(op Operation, dt *doctype.DocType) *contract.Error {
	if dt == nil || op.Context.Source != SourceWorker {
		return ErrPermission
	}
	execution := op.Context.Execution
	if !execution.Valid() || execution.Tenant() != op.Context.TenantID || execution.Actor().PrincipalID != op.Context.Actor.PrincipalID || execution.Actor().PrincipalType != op.Context.Actor.PrincipalType {
		return ErrPermission
	}
	if dt.BusinessScopePolicy == contract.ScopeEntityOwned {
		grant, ok := execution.GrantForScope("workflow.status", "submit", op.Context.BusinessScope)
		if !ok || grant.OwnerOnly {
			return ErrPermission
		}
		return nil
	}
	grant, ok := execution.GrantFor("workflow.status", "submit")
	if !ok || grant.OwnerOnly {
		return ErrPermission
	}
	return nil
}
