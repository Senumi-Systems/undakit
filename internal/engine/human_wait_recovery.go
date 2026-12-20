package engine

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/senumi-systems/undakit-engine/contract"
	kdb "github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/dbaccess"
	knet "github.com/senumi-systems/undakit-engine/internal/net"
	requestsql "github.com/senumi-systems/undakit-engine/internal/requests/sqlstore"
	"github.com/senumi-systems/undakit-engine/internal/sweep"
	"github.com/senumi-systems/undakit-engine/internal/workflow"
	workflowsql "github.com/senumi-systems/undakit-engine/internal/workflow/sqlstore"
)

// StartHumanWaitRecoveryWorker starts the tenant-owned sweeper that expires
// requests and resumes workflows waiting on terminal request or timer states.
// The runtime generation owns cancellation and joins it before DB closure.
func StartHumanWaitRecoveryWorker(runtime *knet.LoadedSite, processCtx context.Context) error {
	if runtime == nil || runtime.DB == nil {
		return fmt.Errorf("tenant runtime and database are required")
	}
	tenant, err := contract.ParseTenantID(runtime.SiteID)
	if err != nil {
		return fmt.Errorf("invalid stable tenant identity: %w", err)
	}
	executionStore, err := workflowsql.NewExecutionStore(runtime.DB, kdb.Resolve(runtime.DBType))
	if err != nil {
		return fmt.Errorf("construct durable workflow execution store: %w", err)
	}
	requestStore, err := requestsql.New(runtime.DB, kdb.Resolve(runtime.DBType))
	if err != nil {
		return fmt.Errorf("construct durable request store: %w", err)
	}
	services := runtime.RuntimeServiceSnapshot()
	recoveryStore := tenantHumanWaitRecoveryStore{requests: requestStore, workflows: executionStore, workflowWake: services.Wakes.Workflow}
	worker, err := workflow.NewHumanWaitRecoveryWorker(recoveryStore, tenant, 25, backgroundSweep, func(err error) {
		if dbaccess.IsBackgroundBusy(err) {
			return
		}
		slog.Warn("workflow human request recovery pass failed", "tenant_id", tenant, "error", err)
	}, services.WorkAdmission.Background())
	if err != nil {
		return fmt.Errorf("construct human request recovery worker: %w", err)
	}
	worker.Wake = services.Wakes.HumanWait.Subscribe()
	if !runtime.StartWorker(processCtx, worker.Run) {
		return fmt.Errorf("tenant runtime generation %d is stopping", runtime.EnsureRuntimeGeneration())
	}
	return nil
}

// tenantHumanWaitRecoveryStore adapts the request and workflow stores to the
// recovery worker. A resumed workflow step makes its instance claimable, so the
// execution worker is woken after each resume that changed something.
type tenantHumanWaitRecoveryStore struct {
	requests interface {
		ExpireDue(context.Context, contract.TenantID, uint16) (uint16, error)
		NextDue(context.Context, contract.TenantID) (time.Time, bool, error)
	}
	workflows interface {
		ResumeTerminalHumanWaits(context.Context, contract.TenantID, uint16) (uint16, error)
		ResumeDueTimedWaits(context.Context, contract.TenantID, uint16) (uint16, error)
		NextTimerDue(context.Context, contract.TenantID) (time.Time, bool, error)
		ResumeEventSignals(context.Context, contract.TenantID, uint16) (uint16, error)
	}
	workflowWake *sweep.Wake
}

func (s tenantHumanWaitRecoveryStore) ExpireDue(ctx context.Context, tenant contract.TenantID, limit uint16) (uint16, error) {
	return s.requests.ExpireDue(ctx, tenant, limit)
}

func (s tenantHumanWaitRecoveryStore) ResumeTerminalHumanWaits(ctx context.Context, tenant contract.TenantID, limit uint16) (uint16, error) {
	resumed, err := s.workflows.ResumeTerminalHumanWaits(ctx, tenant, limit)
	if resumed > 0 {
		s.workflowWake.Signal()
	}
	return resumed, err
}

func (s tenantHumanWaitRecoveryStore) ResumeDueTimedWaits(ctx context.Context, tenant contract.TenantID, limit uint16) (uint16, error) {
	resumed, err := s.workflows.ResumeDueTimedWaits(ctx, tenant, limit)
	if resumed > 0 {
		s.workflowWake.Signal()
	}
	return resumed, err
}

// NextDue is the earliest of the pending request deadline and the waiting
// workflow timer. It reports false when neither is pending.
func (s tenantHumanWaitRecoveryStore) NextDue(ctx context.Context, tenant contract.TenantID) (time.Time, bool, error) {
	requestAt, requestOK, err := s.requests.NextDue(ctx, tenant)
	if err != nil {
		return time.Time{}, false, err
	}
	timerAt, timerOK, err := s.workflows.NextTimerDue(ctx, tenant)
	if err != nil {
		return time.Time{}, false, err
	}
	switch {
	case requestOK && timerOK:
		if timerAt.Before(requestAt) {
			return timerAt, true, nil
		}
		return requestAt, true, nil
	case requestOK:
		return requestAt, true, nil
	case timerOK:
		return timerAt, true, nil
	default:
		return time.Time{}, false, nil
	}
}

func (s tenantHumanWaitRecoveryStore) ResumeEventSignals(ctx context.Context, tenant contract.TenantID, limit uint16) (uint16, error) {
	resumed, err := s.workflows.ResumeEventSignals(ctx, tenant, limit)
	if resumed > 0 {
		s.workflowWake.Signal()
	}
	return resumed, err
}
