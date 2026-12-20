package engine

import (
	"context"
	"database/sql"
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/senumi-systems/undakit-engine/internal/eventbus"

	"github.com/senumi-systems/undakit-engine/internal/auth"
	"github.com/senumi-systems/undakit-engine/internal/dbaccess"
	"github.com/senumi-systems/undakit-engine/internal/natsprovider"
	knet "github.com/senumi-systems/undakit-engine/internal/net"
	"github.com/senumi-systems/undakit-engine/internal/outbox"
	"github.com/senumi-systems/undakit-engine/internal/script"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// ResourceMetrics registers low-cardinality gauges for process and tenant
// resource budgets. Tenant/user IDs and endpoint names are never metric labels.
type ResourceMetrics struct {
	registration metric.Registration
	once         sync.Once
	err          error
}

type ResourceMetricSources struct {
	PlatformDB              *sql.DB
	RealtimeStreams         *RealtimeStreamAdmission
	SessionCache            *auth.SessionCacheBudget
	Uploads                 *UploadAdmission
	AnalyticsQueueAdmission *eventbus.QueueAdmission
	TenantActivation        interface {
		AdmissionSnapshot() ActivationAdmissionSnapshot
	}
	DurableWorkScan interface {
		Snapshot() DurableWorkScannerSnapshot
	}
	NATSRealtime   *natsprovider.Provider
	DeletionWorker *PendingDeletionWorker
}

func RegisterResourceMetrics(tenants *knet.SiteRouter, hooks *AsyncHookWorker, scripts *script.BudgetedRunner, sources ...ResourceMetricSources) (*ResourceMetrics, error) {
	return registerResourceMetrics(otel.Meter("undakit/engine/resources"), tenants, hooks, scripts, sources...)
}

func registerResourceMetrics(meter metric.Meter, tenants *knet.SiteRouter, hooks *AsyncHookWorker, scripts *script.BudgetedRunner, sources ...ResourceMetricSources) (*ResourceMetrics, error) {
	var source ResourceMetricSources
	if len(sources) > 0 {
		source = sources[0]
	}
	names := []string{
		"undakit.db.connections.capacity", "undakit.db.connections.in_use", "undakit.db.connections.waiters", "undakit.db.connections.wait_total", "undakit.db.connections.wait_duration_ns", "undakit.db.connections.rejected",
		"undakit.db.pools.open", "undakit.db.pools.in_use", "undakit.db.pools.idle", "undakit.db.pools.max_open", "undakit.db.pools.wait_total", "undakit.db.pools.wait_duration_ns",
		"undakit.db.operations.total", "undakit.db.operations.duration_ns", "undakit.db.lock_contention.total",
		"undakit.db.work.capacity", "undakit.db.work.active", "undakit.db.work.waiters", "undakit.db.work.wait_total", "undakit.db.work.wait_duration_ns", "undakit.db.work.rejected", "undakit.db.work.maintenance_active", "undakit.db.work.maintenance_capacity",
		"undakit.db.work.background_active", "undakit.db.work.background_capacity", "undakit.db.work.background_waiters", "undakit.db.work.background_skipped",
		"undakit.tenant.runtimes.active", "undakit.tenant.runtimes.retiring",
		"undakit.async_hooks.queue.items", "undakit.async_hooks.queue.bytes", "undakit.async_hooks.queue.max_items", "undakit.async_hooks.queue.max_bytes", "undakit.async_hooks.queue.rejected_items",
		"undakit.scripts.active", "undakit.scripts.waiters", "undakit.scripts.active_tenants", "undakit.scripts.max_active_tenants",
		"undakit.realtime.streams.active", "undakit.realtime.streams.capacity", "undakit.realtime.streams.rejected",
		"undakit.realtime.nats.subscriptions.active", "undakit.realtime.nats.client_pending_messages", "undakit.realtime.nats.client_pending_bytes", "undakit.realtime.nats.client_pending_nonempty_observed_span_ns", "undakit.realtime.nats.application_pending_items", "undakit.realtime.nats.application_pending_bytes", "undakit.realtime.nats.application_capacity_items", "undakit.realtime.nats.application_capacity_bytes", "undakit.realtime.nats.application_oldest_age_upper_bound_ns", "undakit.realtime.nats.client_dropped_messages",
		"undakit.process.goroutines", "undakit.process.heap_alloc_bytes", "undakit.process.heap_sys_bytes", "undakit.process.rss_bytes",
		"undakit.session_cache.entries", "undakit.session_cache.bytes", "undakit.session_cache.max_entries", "undakit.session_cache.max_bytes",
		"undakit.analytics.queue.items", "undakit.analytics.queue.upper_bound_bytes", "undakit.analytics.queue.max_items", "undakit.analytics.queue.max_bytes", "undakit.analytics.queue.oldest_age_upper_bound_ns", "undakit.analytics.events.dropped", "undakit.analytics.events.payload_rejected", "undakit.analytics.listeners.overflows", "undakit.analytics.listeners.registration_rejected",
		"undakit.analytics.process_queued_bytes", "undakit.analytics.process_queue_max_bytes", "undakit.analytics.process_queue_rejected",
		"undakit.analytics.listeners.process_active", "undakit.analytics.listeners.process_capacity", "undakit.analytics.listeners.process_rejected",
		"undakit.session_cache.shared_bytes", "undakit.session_cache.shared_max_bytes",
		"undakit.uploads.active", "undakit.uploads.capacity", "undakit.uploads.active_reserved_bytes", "undakit.uploads.reserved_bytes_capacity", "undakit.uploads.rejected",
		"undakit.tenant.runtimes.capacity",
		"undakit.tenant.activation.waiters", "undakit.tenant.activation.max_waiters", "undakit.tenant.activation.wait_total", "undakit.tenant.activation.wait_duration_ns", "undakit.tenant.activation.rejected",
		"undakit.analytics.listeners.active", "undakit.analytics.listeners.capacity", "undakit.analytics.listeners.queued_items", "undakit.analytics.listeners.queue_upper_bound_bytes", "undakit.analytics.listeners.queue_max_bytes", "undakit.analytics.listeners.oldest_age_upper_bound_ns",
		"undakit.tenant.durable_scan.probes", "undakit.tenant.durable_scan.due_tenants", "undakit.tenant.durable_scan.probe_failures", "undakit.tenant.durable_scan.scan_failures", "undakit.tenant.durable_scan.wake_failures", "undakit.tenant.durable_scan.capacity_rejections", "undakit.tenant.durable_scan.completed_sweeps", "undakit.tenant.durable_scan.last_sweep_age_ns",
		"undakit.scheduler.durable.active", "undakit.scheduler.durable.claims", "undakit.scheduler.durable.claim_failures", "undakit.scheduler.durable.lease_renew_failures", "undakit.scheduler.durable.lease_lost", "undakit.scheduler.durable.uncertain_outcomes", "undakit.scheduler.durable.completion_failures", "undakit.scheduler.durable.pending_occurrences", "undakit.scheduler.durable.oldest_pending_age_ns", "undakit.scheduler.durable.backlog_sample_failures",
		"undakit.outbox.pending_sampled", "undakit.outbox.failed_sampled", "undakit.outbox.publishing_sampled", "undakit.outbox.sample_saturated", "undakit.outbox.oldest_unpublished_age_ns", "undakit.outbox.metrics_refresh_failures", "undakit.outbox.lease_lost",
		"undakit.outbox.blocked_sampled", "undakit.outbox.publish_failures.full", "undakit.outbox.publish_failures.other", "undakit.outbox.archived_rows", "undakit.outbox.archive_failures",
		"undakit.event_stream.messages", "undakit.event_stream.bytes", "undakit.event_stream.max_messages", "undakit.event_stream.max_bytes", "undakit.event_stream.usage_ratio_bps",
		"undakit.platform.deletion.cleanup_attempts", "undakit.platform.deletion.cleanup_failures", "undakit.platform.deletion.admission_rejections",
		"undakit.cloud.product_events.queue_items", "undakit.cloud.product_events.queue_capacity", "undakit.cloud.product_events.dropped",
	}
	descriptions := []string{
		"Allocated physical database connection capacity across configured endpoints", "Physical database connections currently in use", "Database connection waiters", "Cumulative database connection waits", "Cumulative database connection wait duration", "Database connection admission rejections",
		"Open database/sql connections across platform and resident tenant pools", "In-use database/sql connections across platform and resident tenant pools", "Idle database/sql connections across platform and resident tenant pools", "Configured database/sql maximum open connections across platform and resident tenant pools", "Cumulative database/sql connection waits", "Cumulative database/sql connection wait duration",
		"SQL driver operations executed through the shared connector", "Cumulative duration of SQL driver operations", "Database lock contention errors observed by the shared connector",
		"Active database work capacity across configured endpoints", "Active database work units", "Database work waiters", "Cumulative database work waits", "Cumulative database work wait duration", "Database work admission rejections", "Active heavy maintenance work units", "Heavy maintenance work capacity across configured endpoints", "Active background database work units across configured endpoints", "Background database work capacity across configured endpoints", "Background database work waiters", "Cumulative background database passes skipped because the lane was busy",
		"Tenant runtimes in the active directory snapshot", "Tenant runtime generations in retirement",
		"Async hook items queued", "Estimated bytes retained in the async hook queue", "Async hook queue item capacity", "Async hook queue byte capacity", "Rejected async hook items",
		"Active script executions", "Script execution waiters", "Tenant gates with active or waiting script executions", "Maximum script tenant gates",
		"Realtime streams currently using process admission", "Process-wide realtime stream capacity", "Realtime streams rejected by process admission",
		"Active NATS realtime subscriptions", "Messages pending in NATS client subscription buffers", "Bytes pending in NATS client subscription buffers", "Span between consecutive metric samples that observed a NATS client subscription backlog as nonempty; not message age", "Messages pending in Engine application subscription channels", "Conservative byte upper bound for Engine application subscription channels", "Aggregate Engine application channel item capacity", "Aggregate Engine application channel byte capacity", "Conservative upper bound on age of messages waiting in Engine application subscription channels", "Cumulative messages dropped by NATS client realtime subscriptions",
		"Current process goroutine count", "Current process heap allocation bytes", "Current process heap system bytes", "Current process resident set size from the Linux process statm interface",
		"Cached session entries across resident tenants", "Estimated bytes retained by session caches across resident tenants", "Session cache entry capacity across resident tenants", "Session cache byte capacity across resident tenants",
		"Analytics wake-up events queued across resident tenants", "Conservative serialized-payload upper bound for queued analytics events", "Analytics wake-up event capacity across resident tenants", "Analytics wake-up queue byte capacity across resident tenants", "Conservative upper bound on age of queued in-memory analytics wake-up events", "Analytics events rejected or dropped by resident buses since bus startup", "Analytics events rejected by the configured encoded-payload limit", "Analytics listener events dropped because subscriber queues were full", "Analytics subscriber registrations rejected by capacity or lifecycle limits",
		"Conservative queued analytics payload bytes reserved process-wide", "Process-wide conservative analytics queue byte capacity", "Analytics wake-up or subscriber queue reservations rejected by the process-wide byte budget",
		"Active analytics listener registrations reserved across the Engine process", "Process-wide analytics listener registration capacity", "Analytics listener registrations rejected by the process-wide subscription limit",
		"Session snapshot bytes retained across process and tenant session managers", "Shared process session snapshot byte capacity",
		"Uploads admitted by process memory reservation", "Process-wide concurrent upload limit", "Conservative upload processing bytes reserved", "Process-wide conservative upload byte budget", "Upload requests rejected by process admission", "Configured resident tenant runtime capacity",
		"Tenant runtime operations waiting for activation admission", "Tenant activation waiter capacity", "Cumulative tenant activation admission waits", "Cumulative tenant activation admission wait duration", "Tenant activation admission rejections",
		"Registered analytics event listeners across resident tenants", "Configured analytics listener capacity across resident tenants", "Queued analytics listener events", "Conservative serialized-payload upper bound across analytics listener queues", "Conservative serialized-payload capacity across analytics listener queues", "Conservative upper bound on age of queued in-memory analytics subscriber events",
		"Cold-tenant durable-work database probes", "Cold tenants found with due or pending durable work", "Cold-tenant durable-work probe failures", "Directory page or cursor failures in the durable-work scanner", "Tenant activation failures while waking durable work", "Durable-work scan capacity rejections", "Completed durable-work directory sweeps", "Time since last completed durable-work directory sweep",
		"Durable scheduled occurrences currently executing", "Durable scheduled occurrences claimed", "Durable scheduled occurrence claim failures", "Durable scheduler lease renewal failures", "Durable scheduler claims fenced by lease loss", "Durable scheduled occurrences requiring reconciliation", "Durable scheduled occurrence completion failures", "Sampled pending durable scheduled occurrence count across resident tenants", "Oldest sampled pending durable scheduled occurrence age across resident tenants", "Cumulative durable scheduler backlog sample failures",
		"Sampled unpublished pending outbox rows across resident tenants; saturates at the per-state sample limit", "Sampled failed outbox rows across resident tenants; saturates at the per-state sample limit", "Sampled publishing outbox rows across resident tenants; saturates at the per-state sample limit", "Whether any resident tenant outbox state reached the bounded sample limit", "Age of the oldest sampled unpublished outbox event across resident tenants", "Cumulative outbox backlog metric refresh failures", "Cumulative outbox publisher claims fenced by a newer owner",
		"Sampled blocked outbox rows across resident tenants; they wait for destination capacity and do not consume attempts", "Cumulative outbox deliveries refused for destination capacity", "Cumulative outbox deliveries that failed for a reason other than destination capacity", "Cumulative published outbox rows archived and deleted", "Cumulative outbox archive chunks that failed before deletion",
		"Messages retained in the event stream", "Bytes retained in the event stream", "Event stream message limit", "Event stream byte limit", "Event stream bytes as basis points of the byte limit; zero when no byte limit is configured",
		"Pending tenant-deletion cleanup attempts", "Pending tenant-deletion cleanup failures", "Pending tenant-deletion cleanup operations deferred by database admission",
		"Best-effort Cloud product telemetry events waiting in resident tenant relay queues", "Configured capacity of resident tenant Cloud product telemetry queues", "Cloud product telemetry events dropped because payloads were oversized, unsupported, or queues were full",
	}
	if len(descriptions) != len(names) {
		return nil, errors.New("Engine resource metric metadata is incomplete")
	}
	units := make([]string, len(names))
	for index, name := range names {
		units[index] = resourceMetricUnit(name)
	}

	instruments := make([]metric.Int64Observable, 0, len(names))
	observables := make([]metric.Observable, 0, len(names))
	counters := map[string]bool{
		"undakit.db.connections.wait_total": true, "undakit.db.connections.wait_duration_ns": true, "undakit.db.connections.rejected": true,
		"undakit.db.pools.wait_total": true, "undakit.db.pools.wait_duration_ns": true,
		"undakit.db.operations.total": true, "undakit.db.operations.duration_ns": true, "undakit.db.lock_contention.total": true,
		"undakit.db.work.wait_total": true, "undakit.db.work.wait_duration_ns": true, "undakit.db.work.rejected": true,
		"undakit.realtime.streams.rejected": true, "undakit.realtime.nats.client_dropped_messages": true, "undakit.async_hooks.queue.rejected_items": true,
		"undakit.uploads.rejected":                  true,
		"undakit.analytics.events.payload_rejected": true,
		"undakit.analytics.listeners.overflows":     true, "undakit.analytics.listeners.registration_rejected": true,
		"undakit.analytics.process_queue_rejected":     true,
		"undakit.analytics.listeners.process_rejected": true,
		"undakit.tenant.activation.wait_total":         true, "undakit.tenant.activation.wait_duration_ns": true, "undakit.tenant.activation.rejected": true,
		"undakit.tenant.durable_scan.probes": true, "undakit.tenant.durable_scan.due_tenants": true,
		"undakit.tenant.durable_scan.probe_failures": true, "undakit.tenant.durable_scan.scan_failures": true, "undakit.tenant.durable_scan.wake_failures": true,
		"undakit.tenant.durable_scan.capacity_rejections": true, "undakit.tenant.durable_scan.completed_sweeps": true,
		"undakit.scheduler.durable.claims": true, "undakit.scheduler.durable.claim_failures": true,
		"undakit.scheduler.durable.lease_renew_failures": true, "undakit.scheduler.durable.lease_lost": true, "undakit.scheduler.durable.uncertain_outcomes": true,
		"undakit.scheduler.durable.completion_failures": true, "undakit.scheduler.durable.backlog_sample_failures": true,
		"undakit.outbox.metrics_refresh_failures": true, "undakit.outbox.lease_lost": true,
		"undakit.outbox.publish_failures.full": true, "undakit.outbox.publish_failures.other": true, "undakit.outbox.archived_rows": true, "undakit.outbox.archive_failures": true,
		"undakit.platform.deletion.cleanup_attempts": true, "undakit.platform.deletion.cleanup_failures": true,
		"undakit.platform.deletion.admission_rejections": true,
		"undakit.cloud.product_events.dropped":           true,
	}
	for index, name := range names {
		var instrument metric.Int64Observable
		var err error
		if counters[name] {
			instrument, err = meter.Int64ObservableCounter(name, metric.WithDescription(descriptions[index]), metric.WithUnit(units[index]))
		} else {
			instrument, err = meter.Int64ObservableGauge(name, metric.WithDescription(descriptions[index]), metric.WithUnit(units[index]))
		}
		if err != nil {
			return nil, err
		}
		instruments = append(instruments, instrument)
		observables = append(observables, instrument)
	}
	metricIndex := make(map[string]int, len(names))
	for index, name := range names {
		metricIndex[name] = index
	}
	callback := func(ctx context.Context, observer metric.Observer) error {
		values := make(map[string]int64, len(names))
		for _, snapshot := range dbaccess.Snapshots() {
			values["undakit.db.connections.capacity"] += int64(snapshot.Capacity)
			values["undakit.db.connections.in_use"] += int64(snapshot.InUse)
			values["undakit.db.connections.waiters"] += int64(snapshot.Waiters)
			values["undakit.db.connections.wait_total"] += int64(snapshot.WaitCount)
			values["undakit.db.connections.wait_duration_ns"] += snapshot.WaitDuration.Nanoseconds()
			values["undakit.db.connections.rejected"] += int64(snapshot.Rejected)
			values["undakit.db.work.capacity"] += int64(snapshot.Work.Capacity)
			values["undakit.db.work.active"] += int64(snapshot.Work.Active)
			values["undakit.db.work.waiters"] += int64(snapshot.Work.Waiters)
			values["undakit.db.work.wait_total"] += int64(snapshot.Work.WaitCount)
			values["undakit.db.work.wait_duration_ns"] += snapshot.Work.WaitDuration.Nanoseconds()
			values["undakit.db.work.rejected"] += int64(snapshot.Work.Rejected)
			addWorkLaneValues(values, snapshot.Work)
			values["undakit.db.operations.total"] += int64(snapshot.OperationCount)
			values["undakit.db.operations.duration_ns"] += snapshot.OperationDuration.Nanoseconds()
			values["undakit.db.lock_contention.total"] += int64(snapshot.LockContention)
		}
		observePool := func(database *sql.DB) {
			if database == nil {
				return
			}
			stats := database.Stats()
			values["undakit.db.pools.open"] += int64(stats.OpenConnections)
			values["undakit.db.pools.in_use"] += int64(stats.InUse)
			values["undakit.db.pools.idle"] += int64(stats.Idle)
			values["undakit.db.pools.max_open"] += int64(stats.MaxOpenConnections)
			values["undakit.db.pools.wait_total"] += stats.WaitCount
			values["undakit.db.pools.wait_duration_ns"] += stats.WaitDuration.Nanoseconds()
		}
		observePool(source.PlatformDB)
		for _, snapshot := range tenants.AllSnapshots() {
			if snapshot != nil {
				observePool(snapshot.DB)
			}
		}
		values["undakit.tenant.runtimes.active"], values["undakit.tenant.runtimes.retiring"] = int64Pair(tenants.ResourceCounts())
		values["undakit.tenant.runtimes.capacity"] = int64(tenants.ResidentCapacity())
		if source.TenantActivation != nil {
			snapshot := source.TenantActivation.AdmissionSnapshot()
			values["undakit.tenant.activation.waiters"] = int64(snapshot.Waiters)
			values["undakit.tenant.activation.max_waiters"] = int64(snapshot.MaxWaiters)
			values["undakit.tenant.activation.wait_total"] = int64(snapshot.WaitCount)
			values["undakit.tenant.activation.wait_duration_ns"] = snapshot.WaitDuration.Nanoseconds()
			values["undakit.tenant.activation.rejected"] = int64(snapshot.Rejected)
		}
		if source.DurableWorkScan != nil {
			snapshot := source.DurableWorkScan.Snapshot()
			values["undakit.tenant.durable_scan.probes"] = int64(snapshot.Probes)
			values["undakit.tenant.durable_scan.due_tenants"] = int64(snapshot.DueTenants)
			values["undakit.tenant.durable_scan.probe_failures"] = int64(snapshot.ProbeFailures)
			values["undakit.tenant.durable_scan.scan_failures"] = int64(snapshot.ScanFailures)
			values["undakit.tenant.durable_scan.wake_failures"] = int64(snapshot.WakeFailures)
			values["undakit.tenant.durable_scan.capacity_rejections"] = int64(snapshot.CapacityRejections)
			values["undakit.tenant.durable_scan.completed_sweeps"] = int64(snapshot.CompletedSweeps)
			values["undakit.tenant.durable_scan.last_sweep_age_ns"] = snapshot.LastCompletedSweepAge.Nanoseconds()
		}
		if source.DeletionWorker != nil {
			snapshot := source.DeletionWorker.Snapshot()
			values["undakit.platform.deletion.cleanup_attempts"] = int64(snapshot.Attempts)
			values["undakit.platform.deletion.cleanup_failures"] = int64(snapshot.Failures)
			values["undakit.platform.deletion.admission_rejections"] = int64(snapshot.AdmissionRejections)
		}
		addEventStreamUsage(values, source.NATSRealtime)
		if source.NATSRealtime != nil {
			snapshot := source.NATSRealtime.RealtimeBudget()
			values["undakit.realtime.nats.subscriptions.active"] = int64(snapshot.Subscriptions)
			values["undakit.realtime.nats.client_pending_messages"] = int64(snapshot.ClientPendingMessages)
			values["undakit.realtime.nats.client_pending_bytes"] = int64(snapshot.ClientPendingBytes)
			values["undakit.realtime.nats.client_pending_nonempty_observed_span_ns"] = snapshot.ClientPendingNonemptySpan.Nanoseconds()
			values["undakit.realtime.nats.application_pending_items"] = int64(snapshot.ApplicationPendingItems)
			values["undakit.realtime.nats.application_pending_bytes"] = int64(snapshot.ApplicationPendingBytes)
			values["undakit.realtime.nats.application_capacity_items"] = int64(snapshot.ApplicationCapacityItems)
			values["undakit.realtime.nats.application_capacity_bytes"] = int64(snapshot.ApplicationCapacityBytes)
			values["undakit.realtime.nats.application_oldest_age_upper_bound_ns"] = snapshot.ApplicationOldestAge.Nanoseconds()
			values["undakit.realtime.nats.client_dropped_messages"] = int64(snapshot.ClientDroppedMessages)
		}
		if hooks != nil {
			snapshot := hooks.QueueSnapshot()
			values["undakit.async_hooks.queue.items"], values["undakit.async_hooks.queue.bytes"] = int64(snapshot.QueuedItems), int64(snapshot.QueuedBytes)
			values["undakit.async_hooks.queue.max_items"], values["undakit.async_hooks.queue.max_bytes"] = int64(snapshot.MaxQueuedItems), int64(snapshot.MaxQueuedBytes)
			values["undakit.async_hooks.queue.rejected_items"] = int64(snapshot.RejectedItems)
		}
		if scripts != nil {
			snapshot := scripts.Snapshot()
			values["undakit.scripts.active"], values["undakit.scripts.waiters"] = int64(snapshot.Active), int64(snapshot.Waiters)
			values["undakit.scripts.active_tenants"], values["undakit.scripts.max_active_tenants"] = int64(snapshot.ActiveTenants), int64(snapshot.MaxActiveTenants)
		}
		if source.RealtimeStreams != nil {
			snapshot := source.RealtimeStreams.Snapshot()
			values["undakit.realtime.streams.active"], values["undakit.realtime.streams.capacity"], values["undakit.realtime.streams.rejected"] = int64(snapshot.Active), int64(snapshot.Capacity), int64(snapshot.Rejected)
		}
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		values["undakit.process.goroutines"], values["undakit.process.heap_alloc_bytes"], values["undakit.process.heap_sys_bytes"] = int64(runtime.NumGoroutine()), int64(memory.HeapAlloc), int64(memory.HeapSys)
		values["undakit.process.rss_bytes"] = processRSSBytes()
		if tenants != nil {
			for _, loaded := range tenants.AllSites() {
				if loaded == nil {
					continue
				}
				if relay := loaded.RuntimeServiceSnapshot().AnalyticsRelay; relay != nil {
					snapshot := relay.ProductEventQueueSnapshot()
					values["undakit.cloud.product_events.queue_items"] += int64(snapshot.Queued)
					values["undakit.cloud.product_events.queue_capacity"] += int64(snapshot.Capacity)
					values["undakit.cloud.product_events.dropped"] += int64(snapshot.Dropped)
				}
				if worker := loaded.RuntimeServiceSnapshot().Scheduler; worker != nil {
					snapshot := worker.DurableMetrics()
					values["undakit.scheduler.durable.active"] += snapshot.Active
					values["undakit.scheduler.durable.claims"] += snapshot.Claims
					values["undakit.scheduler.durable.claim_failures"] += snapshot.ClaimFailures
					values["undakit.scheduler.durable.lease_renew_failures"] += snapshot.LeaseRenewFailures
					values["undakit.scheduler.durable.lease_lost"] += snapshot.LeaseLost
					values["undakit.scheduler.durable.uncertain_outcomes"] += snapshot.UncertainOutcomes
					values["undakit.scheduler.durable.completion_failures"] += snapshot.CompletionFailures
					values["undakit.scheduler.durable.pending_occurrences"] += snapshot.PendingOccurrences
					if age := snapshot.OldestPendingAge.Nanoseconds(); age > values["undakit.scheduler.durable.oldest_pending_age_ns"] {
						values["undakit.scheduler.durable.oldest_pending_age_ns"] = age
					}
					values["undakit.scheduler.durable.backlog_sample_failures"] += snapshot.BacklogFailures
				}
				addOutboxBacklog(values, loaded.RuntimeServiceSnapshot().OutboxBacklog)
				if loaded.SessionManager != nil {
					sessionCache := loaded.SessionManager.CacheSnapshot()
					values["undakit.session_cache.entries"] += int64(sessionCache.Entries)
					values["undakit.session_cache.bytes"] += int64(sessionCache.Bytes)
					values["undakit.session_cache.max_entries"] += int64(sessionCache.MaxEntries)
					values["undakit.session_cache.max_bytes"] += int64(sessionCache.MaxBytes)
				}
				if snapshotter, ok := loaded.AnalyticsEventBus.(interface {
					QueueBudget() eventbus.QueueBudgetSnapshot
				}); ok {
					queue := snapshotter.QueueBudget()
					values["undakit.analytics.queue.items"] += int64(queue.QueuedItems)
					values["undakit.analytics.queue.upper_bound_bytes"] += int64(queue.UpperBoundBytes)
					values["undakit.analytics.queue.max_items"] += int64(queue.MaxQueuedItems)
					values["undakit.analytics.queue.max_bytes"] += int64(queue.MaxQueuedBytes)
					if int64(queue.OldestAge) > values["undakit.analytics.queue.oldest_age_upper_bound_ns"] {
						values["undakit.analytics.queue.oldest_age_upper_bound_ns"] = int64(queue.OldestAge)
					}
				}
				if loaded.AnalyticsEventBus != nil {
					values["undakit.analytics.events.dropped"] += loaded.AnalyticsEventBus.Dropped()
					if snapshotter, ok := loaded.AnalyticsEventBus.(interface {
						DropCauses() eventbus.DropCauseSnapshot
					}); ok {
						drops := snapshotter.DropCauses()
						values["undakit.analytics.events.payload_rejected"] += drops.PayloadRejected
						values["undakit.analytics.listeners.overflows"] += drops.SubscriberOverflows
						values["undakit.analytics.listeners.registration_rejected"] += drops.SubscriberRegistrationsRejected
					}
				}
				if snapshotter, ok := loaded.AnalyticsEventBus.(interface {
					ListenerQueueBudget() eventbus.ListenerQueueSnapshot
				}); ok {
					queue := snapshotter.ListenerQueueBudget()
					values["undakit.analytics.listeners.active"] += int64(queue.Listeners)
					values["undakit.analytics.listeners.capacity"] += int64(queue.MaxListeners)
					values["undakit.analytics.listeners.queued_items"] += int64(queue.QueuedItems)
					values["undakit.analytics.listeners.queue_upper_bound_bytes"] += int64(queue.UpperBoundBytes)
					values["undakit.analytics.listeners.queue_max_bytes"] += int64(queue.MaxQueuedBytes)
					if int64(queue.OldestAge) > values["undakit.analytics.listeners.oldest_age_upper_bound_ns"] {
						values["undakit.analytics.listeners.oldest_age_upper_bound_ns"] = int64(queue.OldestAge)
					}
				}
			}
		}
		if source.SessionCache != nil {
			snapshot := source.SessionCache.Snapshot()
			values["undakit.session_cache.shared_bytes"], values["undakit.session_cache.shared_max_bytes"] = int64(snapshot.Bytes), int64(snapshot.MaxBytes)
		}
		if source.Uploads != nil {
			snapshot := source.Uploads.Snapshot()
			values["undakit.uploads.active"], values["undakit.uploads.capacity"], values["undakit.uploads.active_reserved_bytes"], values["undakit.uploads.reserved_bytes_capacity"], values["undakit.uploads.rejected"] = int64(snapshot.Active), int64(snapshot.Capacity), int64(snapshot.ActiveBytes), int64(snapshot.MaxBytes), int64(snapshot.Rejected)
		}
		if source.AnalyticsQueueAdmission != nil {
			snapshot := source.AnalyticsQueueAdmission.Snapshot()
			values["undakit.analytics.process_queued_bytes"] = int64(snapshot.UsedBytes)
			values["undakit.analytics.process_queue_max_bytes"] = int64(snapshot.MaxBytes)
			values["undakit.analytics.process_queue_rejected"] = int64(snapshot.RejectedItems)
			values["undakit.analytics.listeners.process_active"] = int64(snapshot.Listeners)
			values["undakit.analytics.listeners.process_capacity"] = int64(snapshot.MaxListeners)
			values["undakit.analytics.listeners.process_rejected"] = int64(snapshot.RejectedListeners)
		}
		for index, instrument := range instruments {
			observer.ObserveInt64(instrument, values[names[index]])
		}
		return nil
	}
	registration, err := meter.RegisterCallback(callback, observables...)
	if err != nil {
		return nil, err
	}
	return &ResourceMetrics{registration: registration}, nil
}

func resourceMetricUnit(name string) string {
	switch {
	case strings.HasSuffix(name, "_ns"):
		return "ns"
	case strings.Contains(name, "bytes"):
		return "By"
	case strings.Contains(name, "wait_total") || strings.Contains(name, "waiters"):
		return "{wait}"
	case strings.Contains(name, "operations.total"):
		return "{operation}"
	case strings.Contains(name, "lock_contention"):
		return "{error}"
	case strings.Contains(name, "connections.") || strings.Contains(name, ".pools."):
		return "{connection}"
	case strings.Contains(name, "goroutines"):
		return "{goroutine}"
	case strings.Contains(name, "active"):
		return "{item}"
	default:
		return "{item}"
	}
}

func (m *ResourceMetrics) Unregister() error {
	if m == nil {
		return nil
	}
	m.once.Do(func() { m.err = m.registration.Unregister() })
	return m.err
}

func int64Pair(a, b int) (int64, int64) { return int64(a), int64(b) }

// addEventStreamUsage copies the last event stream usage sample into values.
// The sample is taken off the collection path by natsprovider's sampler, so
// this performs no I/O; the gauges are omitted until a sample succeeds.
// addWorkLaneValues adds the maintenance and background lane gauges and counters.
func addWorkLaneValues(values map[string]int64, work dbaccess.AdmissionSnapshot) {
	values["undakit.db.work.maintenance_active"] += int64(work.MaintenanceActive)
	values["undakit.db.work.maintenance_capacity"] += int64(work.MaintenanceCapacity)
	values["undakit.db.work.background_active"] += int64(work.BackgroundActive)
	values["undakit.db.work.background_capacity"] += int64(work.BackgroundCapacity)
	values["undakit.db.work.background_waiters"] += int64(work.BackgroundWaiters)
	values["undakit.db.work.background_skipped"] += int64(work.BackgroundSkipped)
}

func addEventStreamUsage(values map[string]int64, provider *natsprovider.Provider) {
	if provider == nil {
		return
	}
	usage, ok := provider.StreamUsage()
	if !ok {
		return
	}
	values["undakit.event_stream.messages"] = int64(usage.StreamMsgs)
	values["undakit.event_stream.bytes"] = int64(usage.StreamBytes)
	values["undakit.event_stream.max_messages"] = int64(usage.StreamMaxMsgs)
	values["undakit.event_stream.max_bytes"] = int64(usage.StreamMaxBytes)
	if usage.StreamMaxBytes > 0 {
		values["undakit.event_stream.usage_ratio_bps"] = int64(usage.StreamBytes) * 10000 / int64(usage.StreamMaxBytes)
	}
}

// addOutboxBacklog copies one tenant's cached outbox backlog sample into values.
func addOutboxBacklog(values map[string]int64, backlog *outbox.BacklogMetrics) {
	if backlog == nil {
		return
	}
	snapshot := backlog.Snapshot(time.Now())
	values["undakit.outbox.pending_sampled"] += snapshot.Pending
	values["undakit.outbox.failed_sampled"] += snapshot.Failed
	values["undakit.outbox.publishing_sampled"] += snapshot.Publishing
	if snapshot.Saturated {
		values["undakit.outbox.sample_saturated"] = 1
	}
	values["undakit.outbox.metrics_refresh_failures"] += snapshot.RefreshFailures
	values["undakit.outbox.lease_lost"] += snapshot.LeaseLost
	values["undakit.outbox.blocked_sampled"] += snapshot.Blocked
	values["undakit.outbox.publish_failures.full"] += snapshot.PublishFailuresFull
	values["undakit.outbox.publish_failures.other"] += snapshot.PublishFailuresOther
	values["undakit.outbox.archived_rows"] += snapshot.ArchivedRows
	values["undakit.outbox.archive_failures"] += snapshot.ArchiveFailures
	if age := snapshot.OldestUnpublishedAge.Nanoseconds(); age > values["undakit.outbox.oldest_unpublished_age_ns"] {
		values["undakit.outbox.oldest_unpublished_age_ns"] = age
	}
}
