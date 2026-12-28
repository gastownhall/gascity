// Package telemetry — recorder.go
// Recording helper functions for all GC telemetry events (Phases 1 & 2).
// Each function emits both an OTel log event (→ VictoriaLogs) and increments
// a metric counter (→ VictoriaMetrics).
package telemetry

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
)

const (
	meterRecorderName = "github.com/gastownhall/gascity"
	loggerName        = "gascity"
)

// BDSlowThreshold is the fixed wall-clock point where an in-flight bd
// subprocess is reported as slow. It is intentionally well below the bd
// wrapper timeout and not operator-tunable.
const BDSlowThreshold = 30 * time.Second

// BDSlowEvent describes the structured fields emitted with bd.slow telemetry.
type BDSlowEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Args      []string  `json:"args"`
	Dir       string    `json:"dir"`
	ElapsedMs int64     `json:"elapsed_ms"`
	AgentID   string    `json:"agent_id,omitempty"`
	Threshold int64     `json:"threshold_ms"`
}

// recorderInstruments holds all lazy-initialized OTel metric instruments.
type recorderInstruments struct {
	// Counters — Phase 1 (11)
	agentStartTotal      metric.Int64Counter
	agentStopTotal       metric.Int64Counter
	agentCrashTotal      metric.Int64Counter
	agentQuarantineTotal metric.Int64Counter
	agentIdleKillTotal   metric.Int64Counter
	agentMaxAgeKillTotal metric.Int64Counter
	reconcileCycleTotal  metric.Int64Counter
	nudgeTotal           metric.Int64Counter
	configReloadTotal    metric.Int64Counter
	controllerTotal      metric.Int64Counter
	supervisorTotal      metric.Int64Counter
	bdTotal              metric.Int64Counter
	slingTotal           metric.Int64Counter

	// Counters — Phase 2 (4)
	poolSpawnTotal  metric.Int64Counter
	poolRemoveTotal metric.Int64Counter
	mailOpsTotal    metric.Int64Counter
	drainTotal      metric.Int64Counter

	// Gauges (1)
	beadStoreHealthy metric.Int64Gauge

	// Histograms — Phase 1 (1)
	bdDurationHist metric.Float64Histogram

	// Histograms — Phase 2 (1)
	poolCheckDurationHist metric.Float64Histogram

	// Nudge queue lock instrumentation
	nudgeQueueLockWaitHist metric.Float64Histogram
	nudgeQueueLockHoldHist metric.Float64Histogram

	// HTTP API request instrumentation
	httpRequestTotal    metric.Int64Counter
	httpRequestDuration metric.Float64Histogram

	// Operation journal recording (O0 shadow ops)
	opsRecordTotal metric.Int64Counter

	// Turn-fenced deliver-now (SESSION-RUNTIME-020)
	turnInterruptTotal metric.Int64Counter

	// Bead-store write conflicts that reached the end of the retry budget
	storeWriteConflictTotal metric.Int64Counter

	// Ready-work legs read as empty instead of failing the read
	readyLegNoticeTotal metric.Int64Counter
}

var (
	instOnce sync.Once
	inst     recorderInstruments
)

// ResetInstrumentsForTest re-arms the lazy instrument bindings (recorder and
// invocation instruments) so the next Record* call re-registers them against
// the current global MeterProvider. It exists so tests can swap in a
// manual-reader SDK provider and observe emissions (mirroring ResetForTest).
// Must be called only from tests, after swapping the global provider, and
// again after restoring it.
func ResetInstrumentsForTest() {
	instOnce = sync.Once{}
	invInstOnce = sync.Once{}
}

// initInstruments registers all recorder metric instruments against the current
// global MeterProvider. Must be called after telemetry.Init so the real
// provider is set. Also called lazily on first use as a safety net.
func initInstruments() {
	instOnce.Do(func() {
		m := otel.GetMeterProvider().Meter(meterRecorderName)

		// Counters
		inst.agentStartTotal, _ = m.Int64Counter("gc.agent.starts.total",
			metric.WithDescription("Total agent session starts"),
		)
		inst.agentStopTotal, _ = m.Int64Counter("gc.agent.stops.total",
			metric.WithDescription("Total agent session stops"),
		)
		inst.agentCrashTotal, _ = m.Int64Counter("gc.agent.crashes.total",
			metric.WithDescription("Total agent crash detections"),
		)
		inst.agentQuarantineTotal, _ = m.Int64Counter("gc.agent.quarantines.total",
			metric.WithDescription("Total agent crash loop quarantines"),
		)
		inst.agentIdleKillTotal, _ = m.Int64Counter("gc.agent.idle_kills.total",
			metric.WithDescription("Total agent idle timeout restarts"),
		)
		inst.agentMaxAgeKillTotal, _ = m.Int64Counter("gc.agent.max_age_kills.total",
			metric.WithDescription("Total agent preemptive max-session-age restarts"),
		)
		inst.reconcileCycleTotal, _ = m.Int64Counter("gc.reconcile.cycles.total",
			metric.WithDescription("Total reconciliation cycles"),
		)
		inst.nudgeTotal, _ = m.Int64Counter("gc.session.nudges.total",
			metric.WithDescription("Total session nudge sends"),
		)
		inst.configReloadTotal, _ = m.Int64Counter("gc.config.reloads.total",
			metric.WithDescription("Total config reload attempts"),
		)
		inst.controllerTotal, _ = m.Int64Counter("gc.controller.lifecycle.total",
			metric.WithDescription("Total controller lifecycle events"),
		)
		inst.supervisorTotal, _ = m.Int64Counter("gc.supervisor.lifecycle.total",
			metric.WithDescription("Total supervisor lifecycle events"),
		)
		inst.bdTotal, _ = m.Int64Counter("gc.bd.calls.total",
			metric.WithDescription("Total bd CLI command invocations"),
		)
		inst.slingTotal, _ = m.Int64Counter("gc.sling.dispatches.total",
			metric.WithDescription("Total sling work dispatches"),
		)

		// Counters — Phase 2
		inst.poolSpawnTotal, _ = m.Int64Counter("gc.pool.spawns.total",
			metric.WithDescription("Total pool member instance spawns"),
		)
		inst.poolRemoveTotal, _ = m.Int64Counter("gc.pool.removes.total",
			metric.WithDescription("Total pool member instance removals"),
		)
		inst.mailOpsTotal, _ = m.Int64Counter("gc.mail.operations.total",
			metric.WithDescription("Total mail operations"),
		)
		inst.drainTotal, _ = m.Int64Counter("gc.drain.transitions.total",
			metric.WithDescription("Total agent drain lifecycle transitions"),
		)

		// Gauges
		inst.beadStoreHealthy, _ = m.Int64Gauge("gc.bead_store.healthy",
			metric.WithDescription("Whether the bead store is healthy (1) or unavailable (0)"),
		)

		// Histograms
		inst.bdDurationHist, _ = m.Float64Histogram("gc.bd.duration_ms",
			metric.WithDescription("bd CLI call round-trip latency in milliseconds"),
			metric.WithUnit("ms"),
		)

		// Histograms — Phase 2
		inst.poolCheckDurationHist, _ = m.Float64Histogram("gc.pool.check.duration_ms",
			metric.WithDescription("Pool scale_check command latency in milliseconds"),
			metric.WithUnit("ms"),
		)

		// Nudge queue lock
		inst.nudgeQueueLockWaitHist, _ = m.Float64Histogram("gc.nudge_queue.lock.wait_ms",
			metric.WithDescription("Time a nudge queue verb waited for the queue lock, in milliseconds"),
			metric.WithUnit("ms"),
		)
		inst.nudgeQueueLockHoldHist, _ = m.Float64Histogram("gc.nudge_queue.lock.hold_ms",
			metric.WithDescription("Time a nudge queue verb held the queue lock, in milliseconds"),
			metric.WithUnit("ms"),
		)

		// HTTP API request instrumentation
		inst.httpRequestTotal, _ = m.Int64Counter("gc.http.requests.total",
			metric.WithDescription("Total HTTP API requests"),
		)
		inst.httpRequestDuration, _ = m.Float64Histogram("gc.http.duration_ms",
			metric.WithDescription("HTTP API request latency in milliseconds"),
			metric.WithUnit("ms"),
		)

		// Operation journal recording
		inst.opsRecordTotal, _ = m.Int64Counter("gc.ops.record.total",
			metric.WithDescription("Total operation-journal recording steps by kind, surface, stage and result"),
		)

		// Turn-fenced deliver-now
		inst.turnInterruptTotal, _ = m.Int64Counter("gc.session.turn_interrupts.total",
			metric.WithDescription("Total turn-fenced deliver-now requests by outcome, degradation and message disposition"),
		)

		// Bead-store write conflicts
		inst.storeWriteConflictTotal, _ = m.Int64Counter("gc.beads.write_conflicts.total",
			metric.WithDescription("Total bead-store writes that met a retryable conflict on their final attempt, by operation, conflict class and outcome"),
		)

		// Ready-work leg notices
		inst.readyLegNoticeTotal, _ = m.Int64Counter("gc.ready.leg_notices.total",
			metric.WithDescription("Total ready-work reads that answered a store as empty instead of failing on it, by leg and reason"),
		)
	})
}

// statusStr returns "ok" or "error" depending on whether err is nil.
func statusStr(err error) string {
	if err != nil {
		return "error"
	}
	return "ok"
}

// emit sends an OTel log event with the given body and key-value attributes.
func emit(ctx context.Context, body string, sev otellog.Severity, attrs ...attribute.KeyValue) {
	logger := otel.GetLoggerProvider().Logger(loggerName)
	var r otellog.Record
	r.SetBody(attribute.StringValue(body))
	r.SetSeverity(sev)
	r.AddAttributes(attrs...)
	logger.Emit(ctx, r)
}

// errKV returns a log KeyValue with the error message, or empty string if nil.
func errKV(err error) attribute.KeyValue {
	if err != nil {
		return attribute.String("error", err.Error())
	}
	return attribute.String("error", "")
}

// severity returns SeverityInfo on success, SeverityError on failure.
func severity(err error) otellog.Severity {
	if err != nil {
		return otellog.SeverityError
	}
	return otellog.SeverityInfo
}

const (
	// maxStdoutLog is the maximum number of bytes of stdout captured in logs.
	maxStdoutLog = 2048
	// maxStderrLog is the maximum number of bytes of stderr captured in logs.
	maxStderrLog = 1024
)

// truncateOutput trims s to max bytes and appends "…" when truncated.
// Avoids splitting multi-byte UTF-8 characters at the boundary.
func truncateOutput(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	// Walk back from the cut point to avoid splitting a multi-byte rune.
	truncated := s[:limit]
	for len(truncated) > 0 && !utf8.ValidString(truncated) {
		truncated = truncated[:len(truncated)-1]
	}
	return truncated + "…"
}

var bdSecretArgs = map[string]struct{}{
	"--password":        {},
	"--remote-password": {},
	"--token":           {},
	"--api-key":         {},
	"--bearer":          {},
}

func sanitizeBDArgs(args []string) []string {
	out := append([]string(nil), args...)
	for i := 0; i < len(out); i++ {
		arg := out[i]
		if flag, _, ok := strings.Cut(arg, "="); ok {
			if _, secret := bdSecretArgs[flag]; secret {
				out[i] = flag + "=<redacted>"
			}
			continue
		}
		if _, secret := bdSecretArgs[arg]; secret && i+1 < len(out) {
			i++
			out[i] = "<redacted>"
		}
	}
	return out
}

func logStringSlice(key string, values []string) attribute.KeyValue {
	otelValues := make([]attribute.Value, 0, len(values))
	for _, value := range values {
		otelValues = append(otelValues, attribute.StringValue(value))
	}
	return attribute.Slice(key, otelValues...)
}

// RecordAgentStart records an agent session start (metrics + log event).
func RecordAgentStart(ctx context.Context, sessionName, agentName string, err error) {
	initInstruments()
	status := statusStr(err)
	inst.agentStartTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("agent", agentName),
			attribute.String("status", status),
		),
	)
	emit(ctx, "agent.start", severity(err),
		attribute.String("session", sessionName),
		attribute.String("agent", agentName),
		attribute.String("status", status),
		errKV(err),
	)
}

// RecordAgentStop records an agent session stop (metrics + log event).
// agentName is the stable agent identity (the pool instance name or qualified
// agent name) and is used for the agent metric label so gc.agent.stops.total
// joins gc.agent.starts.total and the crash/idle-kill/max-age-kill siblings on
// one value space. sessionName is the runtime session name; it stays a
// log-only field because it lives in a sanitized value space (/ -> --, . -> __)
// that cannot be joined against the agent identity.
func RecordAgentStop(ctx context.Context, sessionName, agentName, reason string, err error) {
	initInstruments()
	status := statusStr(err)
	// A blank agent identity cannot be joined against the start/crash/kill
	// counters and only pollutes gc.agent.stops.total with an unattributable
	// series, so skip the metric when identity resolution failed. The log
	// event below still records the stop (keyed by the session name) so the
	// stop itself is never lost.
	if strings.TrimSpace(agentName) != "" {
		inst.agentStopTotal.Add(ctx, 1,
			metric.WithAttributes(
				attribute.String("agent", agentName),
				attribute.String("reason", reason),
				attribute.String("status", status),
			),
		)
	}
	emit(ctx, "agent.stop", severity(err),
		attribute.String("session", sessionName),
		attribute.String("agent", agentName),
		attribute.String("reason", reason),
		attribute.String("status", status),
		errKV(err),
	)
}

// RecordAgentCrash records a detected agent crash (metrics + log event).
func RecordAgentCrash(ctx context.Context, agentName, lastOutput string) {
	initInstruments()
	inst.agentCrashTotal.Add(ctx, 1,
		metric.WithAttributes(attribute.String("agent", agentName)),
	)
	emit(ctx, "agent.crash", otellog.SeverityWarn,
		attribute.String("agent", agentName),
		attribute.String("last_output", truncateOutput(lastOutput, maxStdoutLog)),
	)
}

// RecordAgentQuarantine records a crash loop quarantine (metrics + log event).
func RecordAgentQuarantine(ctx context.Context, agentName string) {
	initInstruments()
	inst.agentQuarantineTotal.Add(ctx, 1,
		metric.WithAttributes(attribute.String("agent", agentName)),
	)
	emit(ctx, "agent.quarantine", otellog.SeverityWarn,
		attribute.String("agent", agentName),
	)
}

// RecordAgentIdleKill records an idle timeout restart (metrics + log event).
func RecordAgentIdleKill(ctx context.Context, agentName string) {
	initInstruments()
	inst.agentIdleKillTotal.Add(ctx, 1,
		metric.WithAttributes(attribute.String("agent", agentName)),
	)
	emit(ctx, "agent.idle_kill", otellog.SeverityInfo,
		attribute.String("agent", agentName),
	)
}

// RecordAgentMaxAgeKill records a preemptive max-session-age restart (metrics + log event).
func RecordAgentMaxAgeKill(ctx context.Context, agentName string) {
	initInstruments()
	inst.agentMaxAgeKillTotal.Add(ctx, 1,
		metric.WithAttributes(attribute.String("agent", agentName)),
	)
	emit(ctx, "agent.max_age_kill", otellog.SeverityInfo,
		attribute.String("agent", agentName),
	)
}

// RecordReconcileCycle records a reconciliation cycle (metrics + log event).
// The metric carries only the cycle count and the started attribute: stops
// are applied asynchronously and skips are per-session decisions, so no
// honest per-tick counts exist for them.
func RecordReconcileCycle(ctx context.Context, started int) {
	initInstruments()
	inst.reconcileCycleTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.Int("started", started),
		),
	)
	emit(ctx, "reconcile.cycle", otellog.SeverityInfo,
		attribute.Int("started", started),
	)
}

// RecordNudge records a session nudge send (metrics + log event).
func RecordNudge(ctx context.Context, target string, err error) {
	initInstruments()
	status := statusStr(err)
	inst.nudgeTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("target", target),
			attribute.String("status", status),
		),
	)
	emit(ctx, "session.nudge", severity(err),
		attribute.String("target", target),
		attribute.String("status", status),
		errKV(err),
	)
}

// RecordConfigReload records a config reload attempt (metrics + log event).
func RecordConfigReload(ctx context.Context, revision, source, outcome string, warningCount int, err error) {
	initInstruments()
	status := statusStr(err)
	inst.configReloadTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("status", status),
			attribute.String("source", source),
			attribute.String("outcome", outcome),
		),
	)
	emit(ctx, "config.reload", severity(err),
		attribute.String("revision", revision),
		attribute.String("status", status),
		attribute.String("source", source),
		attribute.String("outcome", outcome),
		attribute.Int("warning_count", warningCount),
		errKV(err),
	)
}

// RecordControllerLifecycle records a controller lifecycle event (metrics + log event).
// event is "started" or "stopped".
func RecordControllerLifecycle(ctx context.Context, event string) {
	initInstruments()
	inst.controllerTotal.Add(ctx, 1,
		metric.WithAttributes(attribute.String("event", event)),
	)
	emit(ctx, "controller.lifecycle", otellog.SeverityInfo,
		attribute.String("event", event),
	)
}

// RecordSupervisorStarted records a supervisor startup with restart-cause
// attribution (metrics + log event). previousExit classifies how the
// previous supervisor instance exited: "clean", "crash", or "unknown".
func RecordSupervisorStarted(ctx context.Context, previousExit string) {
	initInstruments()
	inst.supervisorTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("event", "started"),
			attribute.String("previous_exit", previousExit),
		),
	)
	emit(ctx, "supervisor.started", otellog.SeverityInfo,
		attribute.String("previous_exit", previousExit),
	)
}

// RecordSling records a sling dispatch (metrics + log event).
// target is the agent/pool qualified name, targetType is "agent" or "pool",
// method is "bead" or "formula".
func RecordSling(ctx context.Context, target, targetType, method string, err error) {
	initInstruments()
	status := statusStr(err)
	inst.slingTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("target", target),
			attribute.String("target_type", targetType),
			attribute.String("method", method),
			attribute.String("status", status),
		),
	)
	emit(ctx, "sling.dispatch", severity(err),
		attribute.String("target", target),
		attribute.String("target_type", targetType),
		attribute.String("method", method),
		attribute.String("status", status),
		errKV(err),
	)
}

// RecordBeadStoreHealth records the bead store health status as a gauge.
// healthy=true sets the gauge to 1, healthy=false sets it to 0.
func RecordBeadStoreHealth(ctx context.Context, cityName string, healthy bool) {
	initInstruments()
	var val int64
	if healthy {
		val = 1
	}
	inst.beadStoreHealthy.Record(ctx, val,
		metric.WithAttributes(attribute.String("city", cityName)),
	)
}

// RecordBDCall records a bd CLI invocation with duration (metrics + log event).
// args is the full argument list; args[0] is used as the subcommand label.
// durationMs is the wall-clock time of the subprocess in milliseconds.
// stdout and stderr are the raw process outputs; both are truncated before logging.
//
// stdout and stderr are only included in the log event when GC_LOG_BD_OUTPUT=true.
func RecordBDCall(ctx context.Context, args []string, durationMs float64, err error, stdout []byte, stderr string) {
	initInstruments()
	subcommand := ""
	if len(args) > 0 {
		subcommand = args[0]
	}
	sanitizedArgs := sanitizeBDArgs(args)
	status := statusStr(err)
	attrs := metric.WithAttributes(
		attribute.String("status", status),
		attribute.String("subcommand", subcommand),
	)
	inst.bdTotal.Add(ctx, 1, attrs)
	inst.bdDurationHist.Record(ctx, durationMs, attrs)
	kvs := []attribute.KeyValue{
		attribute.String("subcommand", subcommand),
		attribute.String("args", strings.Join(sanitizedArgs, " ")),
		attribute.Float64("duration_ms", durationMs),
		attribute.String("status", status),
		errKV(err),
	}
	// stdout/stderr are opt-in: they may contain tokens or PII returned by bd.
	if os.Getenv("GC_LOG_BD_OUTPUT") == "true" {
		kvs = append(kvs,
			attribute.String("stdout", truncateOutput(string(stdout), maxStdoutLog)),
			attribute.String("stderr", truncateOutput(stderr, maxStderrLog)),
		)
	}
	emit(ctx, "bd.call", severity(err), kvs...)
}

// RecordBDSlow records a bd CLI invocation that is still running after the
// fixed slow-call threshold.
func RecordBDSlow(ctx context.Context, args []string, dir, agentID string) {
	event := BDSlowEvent{
		Timestamp: time.Now().UTC(),
		Args:      sanitizeBDArgs(args),
		Dir:       strings.TrimSpace(dir),
		ElapsedMs: BDSlowThreshold.Milliseconds(),
		AgentID:   strings.TrimSpace(agentID),
		Threshold: BDSlowThreshold.Milliseconds(),
	}
	kvs := []attribute.KeyValue{
		attribute.String("timestamp", event.Timestamp.Format(time.RFC3339Nano)),
		logStringSlice("args", event.Args),
		attribute.String("dir", event.Dir),
		attribute.Int64("elapsed_ms", event.ElapsedMs),
		attribute.Int64("threshold_ms", event.Threshold),
	}
	if event.AgentID != "" {
		kvs = append(kvs, attribute.String("agent_id", event.AgentID))
	}
	emit(ctx, "bd.slow", otellog.SeverityWarn, kvs...)
}

// RecordCacheScanLarge records a beads-cache reconcile full scan whose
// result size crossed the caller's warn threshold. The reconcile scan is
// O(active beads) by design and is otherwise silent, so this event makes
// store growth visible before it degrades every reconcile cycle. rig is the
// cache's bead ID prefix; an empty prefix is recorded as "(no-prefix)" to
// match the reconciler's success-log label, so prefix-less stores group
// cleanly in telemetry backends. beadCount is the number of beads the scan
// returned; threshold is the warn threshold that fired; elapsed is the
// wall-clock duration of the backing list call.
func RecordCacheScanLarge(ctx context.Context, rig string, beadCount, threshold int, elapsed time.Duration) {
	rig = strings.TrimSpace(rig)
	if rig == "" {
		rig = "(no-prefix)"
	}
	emit(ctx, "beads.cache.scan_large", otellog.SeverityWarn,
		attribute.String("rig", rig),
		attribute.Int64("bead_count", int64(beadCount)),
		attribute.Int64("threshold", int64(threshold)),
		attribute.Int64("elapsed_ms", elapsed.Milliseconds()),
	)
}

// Outcomes and classes RecordWriteConflict accepts as metric labels. They are
// the whole label vocabulary: every value is a closed token.
const (
	// WriteConflictExhausted marks a write whose final attempt still failed
	// with a retryable conflict.
	WriteConflictExhausted = "exhausted"
	// WriteConflictRecoveredFinal marks a write that succeeded only on its
	// final attempt, so one more conflict would have exhausted it.
	WriteConflictRecoveredFinal = "recovered-final"
)

// RecordWriteConflict records a bead-store write that used its whole retry
// budget: gc.beads.write_conflicts.total always, plus one structured warning
// when the write was exhausted. operation names the store verb and class the
// conflict kind (serialization, cas or transient); outcome is
// WriteConflictExhausted or WriteConflictRecoveredFinal. The metric labels are
// only those closed tokens. The bead id and the attempt count ride the warning
// alone, and no error text or bead content is recorded anywhere, so a store
// error that quotes session text cannot reach a label or a log field.
func RecordWriteConflict(ctx context.Context, operation, beadID, class, outcome string, attempts int) {
	initInstruments()
	inst.storeWriteConflictTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("operation", operation),
			attribute.String("class", class),
			attribute.String("outcome", outcome),
		),
	)
	if outcome != WriteConflictExhausted {
		return
	}
	emit(ctx, "beads.write.conflict_exhausted", otellog.SeverityWarn,
		attribute.String("operation", operation),
		attribute.String("bead_id", beadID),
		attribute.String("class", class),
		attribute.Int64("attempts", int64(attempts)),
	)
}

// RecordReadyLegNotice records a ready-work read that answered one store as
// empty instead of failing on it: gc.ready.leg_notices.total, labeled with the
// leg (city, rig <name> or graph) and the reason token
// (metadata_filter_unsupported). No row, query or error text is recorded.
func RecordReadyLegNotice(ctx context.Context, leg, reason string) {
	initInstruments()
	inst.readyLegNoticeTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("leg", leg),
			attribute.String("reason", reason),
		),
	)
}

// ── Phase 2 recording functions ──────────────────────────────────────────

// RecordPoolSpawn records a pool member instance being spawned (metrics + log event).
func RecordPoolSpawn(ctx context.Context, agent string, instance int) {
	initInstruments()
	inst.poolSpawnTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("agent", agent),
			attribute.Int("instance", instance),
		),
	)
	emit(ctx, "pool.spawn", otellog.SeverityInfo,
		attribute.String("agent", agent),
		attribute.Int("instance", instance),
	)
}

// RecordPoolRemove records a pool member instance being removed (metrics + log event).
// reason is "scale-down", "drain-timeout", "drain-ack", "orphan", etc.
func RecordPoolRemove(ctx context.Context, agent, reason string) {
	initInstruments()
	inst.poolRemoveTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("agent", agent),
			attribute.String("reason", reason),
		),
	)
	emit(ctx, "pool.remove", otellog.SeverityInfo,
		attribute.String("agent", agent),
		attribute.String("reason", reason),
	)
}

// RecordPoolCheck records a pool scale_check command execution (metrics + log event).
func RecordPoolCheck(ctx context.Context, agent string, durationMs float64, desired int, err error) {
	initInstruments()
	status := statusStr(err)
	inst.poolCheckDurationHist.Record(ctx, durationMs,
		metric.WithAttributes(
			attribute.String("agent", agent),
			attribute.String("status", status),
		),
	)
	emit(ctx, "pool.check", severity(err),
		attribute.String("agent", agent),
		attribute.Float64("duration_ms", durationMs),
		attribute.Int("desired", desired),
		attribute.String("status", status),
		errKV(err),
	)
}

// RecordNudgeQueueLock records one acquisition of the nudge queue's lock: the
// verb that took it, its outcome ("ok", "error", "busy"), and how long it
// waited for and held the lock.
func RecordNudgeQueueLock(ctx context.Context, verb, outcome string, waitMs, holdMs float64) {
	initInstruments()
	attrs := metric.WithAttributes(
		attribute.String("verb", verb),
		attribute.String("outcome", outcome),
	)
	inst.nudgeQueueLockWaitHist.Record(ctx, waitMs, attrs)
	inst.nudgeQueueLockHoldHist.Record(ctx, holdMs, attrs)
}

// RecordMailOp records a mail operation (metrics + log event).
// operation is "send", "read", "reply", "delete", "archive", "mark_read", "mark_unread".
func RecordMailOp(ctx context.Context, operation string, err error) {
	initInstruments()
	status := statusStr(err)
	inst.mailOpsTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("operation", operation),
			attribute.String("status", status),
		),
	)
	emit(ctx, "mail.operation", severity(err),
		attribute.String("operation", operation),
		attribute.String("status", status),
		errKV(err),
	)
}

// RecordHTTPRequest records an API request with method, route, status, duration,
// and the data source used to fulfill it (memory, cache, bd_subprocess, sql).
func RecordHTTPRequest(ctx context.Context, method, route string, status int, durationMs float64, dataSource string) {
	initInstruments()
	statusStr := "ok"
	if status >= 500 {
		statusStr = "error"
	}
	attrs := metric.WithAttributes(
		attribute.String("method", method),
		attribute.String("route", route),
		attribute.Int("status", status),
		attribute.String("data_source", dataSource),
	)
	inst.httpRequestTotal.Add(ctx, 1, attrs)
	inst.httpRequestDuration.Record(ctx, durationMs, attrs)

	sev := otellog.SeverityInfo
	if durationMs > 1000 {
		sev = otellog.SeverityWarn
	}
	emit(ctx, "http.request", sev,
		attribute.String("method", method),
		attribute.String("route", route),
		attribute.Int("status", status),
		attribute.Float64("duration_ms", durationMs),
		attribute.String("data_source", dataSource),
		attribute.String("status_class", statusStr),
	)
}

// RecordDrainTransition records a drain lifecycle transition (metrics + log event).
// transition is "begin", "complete", "cancel", "timeout".
func RecordDrainTransition(ctx context.Context, sessionName, reason, transition string) {
	initInstruments()
	inst.drainTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("session", sessionName),
			attribute.String("reason", reason),
			attribute.String("transition", transition),
		),
	)
	emit(ctx, "drain.transition", otellog.SeverityInfo,
		attribute.String("session", sessionName),
		attribute.String("reason", reason),
		attribute.String("transition", transition),
	)
}

// RecordOpRecord counts one step of recording an operation-journal op
// (gc.ops.record.total). kind is the op kind, or empty for a controller op
// sweeper pass that failed as a whole; surface is api, cli or controller;
// stage is admit, close, adopt or sweep, or open for a sweeper pass that
// could not open the op store; result is recorded, unrecorded, replayed,
// adopted, busy, key_reuse, refused, closed, left_open, failed or late.
// unrecordedReason says why a request ran unrecorded or, in require mode, was
// refused (store_unavailable, type_unregistered, no_namespace,
// payload_too_large, invalid_key, invalid_request, unmaterialized_target,
// no_generation, unreadable_target, propose_error, or not_recorded_by_default
// for a gate auto only by its builtin default over a sessions store that is
// not SQLite-backed), or, for a sweeper pass
// that failed as a whole, the failure's degrade class (store_error,
// contention, conditional_writes_unsupported, type_unregistered,
// no_namespace); it is empty for every other result. Every value is a closed
// token, so the label set stays bounded; no op id or key is ever a label.
func RecordOpRecord(ctx context.Context, kind, surface, stage, result, unrecordedReason string) {
	initInstruments()
	inst.opsRecordTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("kind", kind),
			attribute.String("surface", surface),
			attribute.String("stage", stage),
			attribute.String("result", result),
			attribute.String("unrecorded_reason", unrecordedReason),
		),
	)
}

// RecordTurnInterrupt records one turn-fenced deliver-now
// (gc.session.turn_interrupts.total and a session.turn_interrupt log event).
// outcome is settled, no_turn, stale, unsettled or unavailable; degradation is
// unfenced_interrupt or empty; disposition is delivered, queued, deferred or
// failed. The metric labels are only these closed tokens, so the label set
// stays bounded; the session and turn ride the log event alone, and no
// message text is recorded.
func RecordTurnInterrupt(ctx context.Context, sessionName, turnID, outcome, degradation, disposition string, err error) {
	initInstruments()
	inst.turnInterruptTotal.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("outcome", outcome),
			attribute.String("degradation", degradation),
			attribute.String("message_disposition", disposition),
		),
	)
	emit(ctx, "session.turn_interrupt", severity(err),
		attribute.String("session", sessionName),
		attribute.String("turn", turnID),
		attribute.String("outcome", outcome),
		attribute.String("degradation", degradation),
		attribute.String("message_disposition", disposition),
		errKV(err),
	)
}
