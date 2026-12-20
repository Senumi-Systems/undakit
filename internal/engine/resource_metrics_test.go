package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/senumi-systems/undakit-engine/internal/cloudrelay"
	"github.com/senumi-systems/undakit-engine/internal/eventbus"
	"github.com/senumi-systems/undakit-engine/internal/eventstream"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/senumi-systems/undakit-engine/internal/auth"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/net"
	"github.com/senumi-systems/undakit-engine/internal/outbox"
	"github.com/senumi-systems/undakit-engine/internal/scheduler"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestResourceMetricsRegisterAndObserveProcessResourceGauges(t *testing.T) {
	reader := metric.NewManualReader()
	provider := metric.NewMeterProvider(metric.WithReader(reader))
	bus := eventbus.NewChannelBus(2, 1024)
	defer bus.Close()
	fanout, err := eventbus.NewMultiBus(bus)
	if err != nil {
		t.Fatal("create analytics listener fanout:", err)
	}
	defer fanout.Close()
	listener := fanout.NewListenerQueue(false)
	if err := fanout.TryAddListener(listener); err != nil {
		t.Fatal("register analytics listener:", err)
	}
	if err = bus.Publish(eventstream.ChangeEvent{ID: "metric-event", Site: "tenant", Doctype: "Thing", DocName: "1", Operation: eventstream.EventInsert}); err != nil {
		t.Fatal("publish analytics metric fixture:", err)
	}
	if err = bus.Publish(eventstream.ChangeEvent{ID: "metric-oversized", Site: "tenant", Doctype: "Thing", DocName: "2", Operation: eventstream.EventInsert, Data: map[string]any{"payload": strings.Repeat("x", 2048)}}); err == nil {
		t.Fatal("oversized analytics fixture was accepted")
	}
	deadline := time.Now().Add(time.Second)
	for len(listener) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(listener) != 1 {
		t.Fatal("analytics listener did not receive queued metric event")
	}
	schedulerWorker := scheduler.New(nil, nil, nil, nil)
	tenantDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatal("create tenant pool metric fixture:", err)
	}
	defer tenantDB.Close()
	tenantDB.SetMaxOpenConns(3)
	loaded := &net.LoadedSite{SiteID: "metrics-tenant", Name: "metrics-tenant", DB: tenantDB, AnalyticsEventBus: fanout}
	services := loaded.RuntimeServiceSnapshot()
	cloudRelay := cloudrelay.New(nil, loaded.Name, cloudrelay.Config{AccountID: "metrics-account"})
	cloudEvent := cloudrelay.ProductEvent{Kind: "first_login", Properties: cloudrelay.FirstLoginProperties{User: "user@example.invalid"}}
	for i := 0; i < 32; i++ {
		if !cloudRelay.EnqueueProductEvent(cloudEvent, "") {
			t.Fatalf("enqueue Cloud telemetry metric fixture %d", i)
		}
	}
	if cloudRelay.EnqueueProductEvent(cloudEvent, "") {
		t.Fatal("Cloud telemetry metric fixture exceeded bounded queue")
	}
	services.AnalyticsRelay = cloudRelay
	services.Scheduler = schedulerWorker
	backlog := &outbox.BacklogMetrics{}
	backlog.RecordLeaseLost()
	// Outbox metrics are sampled through their own publisher DB; the OTel
	// callback below must read only the cached snapshot.
	backlogDB, backlogMock, err := sqlmock.New()
	if err != nil {
		t.Fatal("create outbox backlog DB fixture:", err)
	}
	defer backlogDB.Close()
	backlogMock.ExpectQuery(`SELECT created_at FROM _undakit_outbox WHERE status = \? ORDER BY created_at ASC LIMIT \?`).
		WithArgs("pending", outbox.BacklogSampleLimit).
		WillReturnRows(sqlmock.NewRows([]string{"created_at"}).AddRow(time.Now().Add(-12 * time.Second)))
	backlogMock.ExpectQuery(`SELECT created_at FROM _undakit_outbox WHERE status = \? ORDER BY created_at ASC LIMIT \?`).
		WithArgs("failed", outbox.BacklogSampleLimit).
		WillReturnRows(sqlmock.NewRows([]string{"created_at"}))
	backlogMock.ExpectQuery(`SELECT created_at FROM _undakit_outbox WHERE status = \? ORDER BY created_at ASC LIMIT \?`).
		WithArgs("publishing", outbox.BacklogSampleLimit).
		WillReturnRows(sqlmock.NewRows([]string{"created_at"}))
	backlogMock.ExpectQuery(`SELECT created_at FROM _undakit_outbox WHERE status = \? ORDER BY created_at ASC LIMIT \?`).
		WithArgs("blocked", outbox.BacklogSampleLimit).
		WillReturnRows(sqlmock.NewRows([]string{"created_at"}))
	if err := backlog.Refresh(context.Background(), &outbox.Publisher{DB: backlogDB, Dialect: db.Resolve("mysql")}); err != nil {
		t.Fatalf("refresh outbox backlog fixture: %v", err)
	}
	if err := backlogMock.ExpectationsWereMet(); err != nil {
		t.Fatalf("outbox backlog SQL sample: %v", err)
	}
	services.OutboxBacklog = backlog
	loaded.RuntimeServices = &services
	router, err := net.NewSiteRouterWithRetirementLimit([]*net.LoadedSite{loaded}, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	realtime, err := NewRealtimeStreamAdmission(3)
	if err != nil {
		t.Fatal("create realtime admission:", err)
	}
	release, err := realtime.Acquire(context.Background())
	if err != nil {
		t.Fatal("acquire realtime stream:", err)
	}
	defer release()
	sessionBudget, err := auth.NewSessionCacheBudget(4096)
	if err != nil {
		t.Fatal("create session cache budget:", err)
	}
	uploads, err := NewUploadAdmission(2, 4096)
	if err != nil {
		t.Fatal("create upload admission:", err)
	}
	releaseUpload, err := uploads.Acquire(context.Background(), 1024)
	if err != nil {
		t.Fatal("reserve upload budget:", err)
	}
	defer releaseUpload()
	listenerQueueAdmission, err := eventbus.NewQueueAdmissionWithLimits(2048, 2)
	if err != nil {
		t.Fatal("create listener queue admission:", err)
	}
	if !listenerQueueAdmission.TryAcquire(512) || listenerQueueAdmission.TryAcquire(2048) {
		t.Fatal("listener queue admission did not enforce its process-wide byte limit")
	}
	if !listenerQueueAdmission.TryAcquireListener() || !listenerQueueAdmission.TryAcquireListener() || listenerQueueAdmission.TryAcquireListener() {
		t.Fatal("analytics listener admission did not enforce its process-wide count limit")
	}
	durableScan := &DurableWorkScanner{}
	durableScan.probes.Store(7)
	durableScan.due.Store(2)
	durableScan.probeFails.Store(1)
	durableScan.scanFails.Store(2)
	durableScan.wakeFails.Store(1)
	durableScan.capacity.Store(1)
	durableScan.sweeps.Store(3)
	durableScan.lastSweep = time.Now().Add(-2 * time.Second)
	platformDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatal("create platform pool metric fixture:", err)
	}
	defer platformDB.Close()
	platformDB.SetMaxOpenConns(7)
	deletionWorker := &PendingDeletionWorker{}
	deletionWorker.attempts.Store(4)
	deletionWorker.failures.Store(2)
	deletionWorker.rejected.Store(3)
	metrics, err := registerResourceMetrics(provider.Meter("resource-metrics-test"), router, nil, nil, ResourceMetricSources{PlatformDB: platformDB, RealtimeStreams: realtime, SessionCache: sessionBudget, Uploads: uploads, AnalyticsQueueAdmission: listenerQueueAdmission, DurableWorkScan: durableScan, DeletionWorker: deletionWorker})
	if err != nil {
		t.Fatal("register resource metrics:", err)
	}
	var result metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &result); err != nil {
		t.Fatal("collect resource metrics:", err)
	}
	values := make(map[string]int64)
	names := make(map[string]bool)
	for _, scope := range result.ScopeMetrics {
		for _, item := range scope.Metrics {
			names[item.Name] = true
			gauge, ok := item.Data.(metricdata.Gauge[int64])
			if ok && len(gauge.DataPoints) > 0 {
				values[item.Name] = gauge.DataPoints[0].Value
				continue
			}
			if sum, ok := item.Data.(metricdata.Sum[int64]); ok && len(sum.DataPoints) > 0 {
				values[item.Name] = sum.DataPoints[0].Value
			}
		}
	}
	if values["undakit.tenant.runtimes.active"] != 1 || values["undakit.tenant.runtimes.retiring"] != 0 || values["undakit.tenant.runtimes.capacity"] != 2 {
		t.Fatalf("tenant resource gauges = %v", values)
	}
	if values["undakit.process.goroutines"] <= 0 {
		t.Fatalf("goroutine gauge missing or invalid: %v", values)
	}
	if values["undakit.platform.deletion.cleanup_attempts"] != 4 || values["undakit.platform.deletion.cleanup_failures"] != 2 || values["undakit.platform.deletion.admission_rejections"] != 3 {
		t.Fatalf("pending deletion worker counters = %v", values)
	}
	if values["undakit.cloud.product_events.queue_items"] != 32 || values["undakit.cloud.product_events.queue_capacity"] != 32 || values["undakit.cloud.product_events.dropped"] != 1 {
		t.Fatalf("Cloud product event queue metrics = %v", values)
	}
	if values["undakit.outbox.pending_sampled"] != 1 || values["undakit.outbox.failed_sampled"] != 0 || values["undakit.outbox.publishing_sampled"] != 0 || values["undakit.outbox.sample_saturated"] != 0 || values["undakit.outbox.oldest_unpublished_age_ns"] < int64(12*time.Second) || values["undakit.outbox.lease_lost"] != 1 {
		t.Fatalf("cached outbox backlog metrics = %v", values)
	}
	if values["undakit.scheduler.durable.pending_occurrences"] != 0 || values["undakit.scheduler.durable.oldest_pending_age_ns"] != 0 || values["undakit.scheduler.durable.backlog_sample_failures"] != 0 || values["undakit.scheduler.durable.lease_lost"] != 0 {
		t.Fatalf("cached scheduler backlog metrics = %v", values)
	}
	if values["undakit.db.pools.max_open"] != 10 || values["undakit.db.pools.open"] != 2 || values["undakit.db.pools.in_use"] != 0 || values["undakit.db.pools.idle"] != 2 {
		t.Fatalf("database/sql pool gauges = %v", values)
	}
	if processRSSBytes() > 0 && values["undakit.process.rss_bytes"] <= 0 {
		t.Fatalf("resident-set gauge missing or invalid: %v", values)
	}
	if values["undakit.realtime.streams.active"] != 1 || values["undakit.realtime.streams.capacity"] != 3 || values["undakit.realtime.streams.rejected"] != 0 {
		t.Fatalf("realtime stream gauges = %v", values)
	}
	if values["undakit.analytics.queue.items"] != 0 || values["undakit.analytics.queue.upper_bound_bytes"] != 0 || values["undakit.analytics.queue.max_items"] != 2 || values["undakit.analytics.queue.max_bytes"] != 2048 || values["undakit.analytics.queue.oldest_age_upper_bound_ns"] != 0 {
		t.Fatalf("analytics queue metrics = %v", values)
	}
	if values["undakit.analytics.listeners.active"] != 1 || values["undakit.analytics.listeners.capacity"] != eventbus.DefaultMaxListeners || values["undakit.analytics.listeners.queued_items"] != 1 || values["undakit.analytics.listeners.queue_upper_bound_bytes"] != 1024 || values["undakit.analytics.listeners.queue_max_bytes"] != eventbus.MaxListenerQueueSize*1024 || values["undakit.analytics.listeners.oldest_age_upper_bound_ns"] <= 0 {
		t.Fatalf("analytics listener queue metrics = %v", values)
	}
	if values["undakit.analytics.events.dropped"] != 1 {
		t.Fatalf("analytics rejected/dropped event gauge = %v, want 1", values)
	}
	if values["undakit.analytics.events.payload_rejected"] != 1 || values["undakit.analytics.listeners.overflows"] != 0 || values["undakit.analytics.listeners.registration_rejected"] != 0 {
		t.Fatalf("analytics drop-cause counters = %v", values)
	}
	if values["undakit.session_cache.shared_bytes"] != 0 || values["undakit.session_cache.shared_max_bytes"] != 4096 {
		t.Fatalf("shared session cache metrics = %v", values)
	}
	if values["undakit.uploads.active"] != 1 || values["undakit.uploads.capacity"] != 2 || values["undakit.uploads.active_reserved_bytes"] != 1024 || values["undakit.uploads.reserved_bytes_capacity"] != 4096 {
		t.Fatalf("upload admission metrics = %v", values)
	}
	if values["undakit.analytics.process_queued_bytes"] != 512 || values["undakit.analytics.process_queue_max_bytes"] != 2048 || values["undakit.analytics.process_queue_rejected"] != 1 {
		t.Fatalf("process analytics listener queue metrics = %v", values)
	}
	if values["undakit.analytics.listeners.process_active"] != 2 || values["undakit.analytics.listeners.process_capacity"] != 2 || values["undakit.analytics.listeners.process_rejected"] != 1 {
		t.Fatalf("process analytics listener count metrics = %v", values)
	}
	if values["undakit.tenant.durable_scan.probes"] != 7 || values["undakit.tenant.durable_scan.due_tenants"] != 2 || values["undakit.tenant.durable_scan.probe_failures"] != 1 || values["undakit.tenant.durable_scan.scan_failures"] != 2 || values["undakit.tenant.durable_scan.wake_failures"] != 1 || values["undakit.tenant.durable_scan.capacity_rejections"] != 1 || values["undakit.tenant.durable_scan.completed_sweeps"] != 3 || values["undakit.tenant.durable_scan.last_sweep_age_ns"] <= 0 {
		t.Fatalf("durable work scan metrics = %v", values)
	}
	for _, name := range []string{"undakit.db.connections.wait_total", "undakit.db.connections.rejected", "undakit.db.pools.open", "undakit.db.pools.in_use", "undakit.db.pools.idle", "undakit.db.pools.max_open", "undakit.db.pools.wait_total", "undakit.db.pools.wait_duration_ns", "undakit.db.operations.total", "undakit.db.operations.duration_ns", "undakit.db.lock_contention.total", "undakit.db.work.wait_duration_ns", "undakit.db.work.maintenance_active", "undakit.db.work.maintenance_capacity", "undakit.async_hooks.queue.rejected_items", "undakit.tenant.runtimes.active", "undakit.tenant.runtimes.capacity", "undakit.tenant.activation.waiters", "undakit.tenant.activation.max_waiters", "undakit.tenant.activation.wait_total", "undakit.tenant.activation.wait_duration_ns", "undakit.tenant.activation.rejected", "undakit.process.rss_bytes", "undakit.analytics.events.dropped", "undakit.analytics.events.payload_rejected", "undakit.analytics.listeners.overflows", "undakit.analytics.listeners.registration_rejected", "undakit.analytics.listeners.active", "undakit.analytics.listeners.capacity", "undakit.analytics.listeners.queued_items", "undakit.analytics.listeners.queue_upper_bound_bytes", "undakit.analytics.listeners.queue_max_bytes", "undakit.analytics.listeners.oldest_age_upper_bound_ns", "undakit.analytics.process_queued_bytes", "undakit.analytics.process_queue_max_bytes", "undakit.analytics.process_queue_rejected", "undakit.analytics.listeners.process_active", "undakit.analytics.listeners.process_capacity", "undakit.analytics.listeners.process_rejected", "undakit.session_cache.bytes", "undakit.session_cache.max_bytes", "undakit.realtime.streams.active", "undakit.realtime.streams.capacity", "undakit.realtime.streams.rejected", "undakit.realtime.nats.subscriptions.active", "undakit.realtime.nats.client_pending_messages", "undakit.realtime.nats.client_pending_bytes", "undakit.realtime.nats.client_pending_nonempty_observed_span_ns", "undakit.realtime.nats.application_pending_items", "undakit.realtime.nats.application_pending_bytes", "undakit.realtime.nats.application_capacity_items", "undakit.realtime.nats.application_capacity_bytes", "undakit.realtime.nats.application_oldest_age_upper_bound_ns", "undakit.realtime.nats.client_dropped_messages", "undakit.analytics.queue.items", "undakit.analytics.queue.upper_bound_bytes", "undakit.analytics.queue.max_items", "undakit.analytics.queue.max_bytes", "undakit.analytics.queue.oldest_age_upper_bound_ns", "undakit.session_cache.shared_bytes", "undakit.session_cache.shared_max_bytes", "undakit.uploads.active", "undakit.uploads.capacity", "undakit.uploads.active_reserved_bytes", "undakit.uploads.reserved_bytes_capacity", "undakit.uploads.rejected", "undakit.scheduler.durable.active", "undakit.scheduler.durable.claims", "undakit.scheduler.durable.claim_failures", "undakit.scheduler.durable.lease_renew_failures", "undakit.scheduler.durable.uncertain_outcomes", "undakit.scheduler.durable.completion_failures", "undakit.outbox.pending_sampled", "undakit.outbox.failed_sampled", "undakit.outbox.publishing_sampled", "undakit.outbox.sample_saturated", "undakit.outbox.oldest_unpublished_age_ns", "undakit.outbox.metrics_refresh_failures", "undakit.outbox.lease_lost"} {
		if !names[name] {
			t.Errorf("resource metric %s was not exported", name)
		}
	}
	for _, name := range []string{"undakit.scheduler.durable.pending_occurrences", "undakit.scheduler.durable.oldest_pending_age_ns", "undakit.scheduler.durable.backlog_sample_failures", "undakit.scheduler.durable.lease_lost"} {
		if !names[name] {
			t.Errorf("resource metric %s was not exported", name)
		}
	}
	for _, name := range []string{"undakit.tenant.durable_scan.probes", "undakit.tenant.durable_scan.due_tenants", "undakit.tenant.durable_scan.probe_failures", "undakit.tenant.durable_scan.scan_failures", "undakit.tenant.durable_scan.wake_failures", "undakit.tenant.durable_scan.capacity_rejections", "undakit.tenant.durable_scan.completed_sweeps", "undakit.tenant.durable_scan.last_sweep_age_ns"} {
		if !names[name] {
			t.Errorf("resource metric %s was not exported", name)
		}
	}
	for _, name := range []string{"undakit.cloud.product_events.queue_items", "undakit.cloud.product_events.queue_capacity", "undakit.cloud.product_events.dropped"} {
		if !names[name] {
			t.Errorf("resource metric %s was not exported", name)
		}
	}
	telemetryShutdown := false
	resources := &ProcessResources{ResourceMetrics: metrics, TelemetryShutdown: func(context.Context) error {
		telemetryShutdown = true
		return nil
	}}
	if err := resources.Shutdown(context.Background()); err != nil {
		t.Fatal("shutdown process resources:", err)
	}
	if !telemetryShutdown {
		t.Fatal("telemetry provider did not shut down after resource metrics were unregistered")
	}
	if err := provider.Shutdown(context.Background()); err != nil {
		t.Fatal("shutdown metric provider:", err)
	}
}
