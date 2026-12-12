package runtime

import "fmt"

// RPP (Runtime Provider Protocol) is the versioned wire contract spoken
// to out-of-process runtime providers. Version 0 is the exec contract
// (one process invocation per op, payloads on stdin/stdout, exit 2 =
// unknown op). The protocol description scripts are written against is
// docs/reference/exec-session-provider.md; the behavior ledger is
// internal/runtime/REQUIREMENTS.md (RUNTIME-RPP rows).

// ProtocolVersion0 is the current Runtime Provider Protocol version.
const ProtocolVersion0 = 0

// Capability strings an executable may declare in its `protocol`
// handshake. Unknown strings are ignored for forward compatibility.
const (
	// ProtocolCapabilityReportAttachment declares that the executable
	// implements `is-attached <name>` with meaningful results, enabling
	// ProviderCapabilities.CanReportAttachment.
	ProtocolCapabilityReportAttachment = "report-attachment"
	// ProtocolCapabilityReportActivity declares that
	// `get-last-activity <name>` returns meaningful results, enabling
	// ProviderCapabilities.CanReportActivity.
	ProtocolCapabilityReportActivity = "report-activity"
	// ProtocolCapabilityConnectionExec declares that the executable implements
	// the `exec` connection op (RPP-CONN-001) with the op's process exit code
	// carrying the in-box command's exit code. The controller uses this to read
	// an exec-op exit of 2 as the command's own exit code rather than the RPP
	// "unknown op" sentinel (ErrExecUnsupported) — disambiguating the overloaded
	// exit 2 at the exec-connection seam. Without carrier.ops, driving tries
	// tmux over exec even when proc.exec is undeclared; only ErrExecUnsupported
	// enables dedicated-op fallback.
	ProtocolCapabilityConnectionExec = "proc.exec"
	// ProtocolCapabilityCarrierOps selects dedicated nudge, peek, send-keys,
	// interrupt and clear-scrollback ops instead of tmux over exec. All five
	// ops are required, so an exit 2 from one is a failure rather than the
	// unknown-op no-op, and gc sends no tmux commands after selection. With
	// it, input-fence has no effect (fencing is none), and start is welded
	// unless the pack also declares proc.provision and proc.launch. Tmux
	// remains the undeclared default.
	ProtocolCapabilityCarrierOps = "carrier.ops"
	// ProtocolCapabilityInputFence declares that the box's tmux can take
	// fenced input (RUNTIME-CONTRACT-009): tmux 3.0 or later, the `main`
	// session present when `start` returns, and `sh`. Declared with
	// proc.exec and without carrier.ops, it makes gc publish each agent pane's input fence and guard
	// fenced input over the exec connection (InputFencingAtomic); without it
	// the pack reports InputFencingNone, and starts and launches touch no
	// fence.
	ProtocolCapabilityInputFence = "input-fence"
	// ProtocolCapabilityIdleBoundary declares that the selected carrier can
	// answer Peek for the agent. The default tmux carrier needs proc.exec and
	// the in-box session `main`; carrier.ops reads through the peek op instead,
	// and keeps each session's ready prompt in the pack's metadata, so it also
	// needs set-meta and get-meta to round-trip GC_READY_PROMPT_PREFIX byte
	// for byte. With report-activity and report-attachment this enables
	// WaitForIdle, ready-prompt recovery, the idle-proof budget and full idle
	// sleep. RPP-CONN-002 proves the selected carrier's liveness and read (and
	// the carrier.ops prompt store, which `gc runtime check` requires too),
	// separately from production's prompt classification.
	ProtocolCapabilityIdleBoundary = "idle-boundary"
	// The proc.* / tty.* tokens below form the connection-plane capability
	// family — a dotted namespace parallel to the env.* family, distinct from
	// the flat session-control tokens above. They are reserved now and gain
	// their ops + capability-gated conformance entries with the connection
	// rewrite; nothing consumes them yet.
	//
	// ProtocolCapabilityProcStream declares that the executable implements the
	// persistent bidirectional `stream` connection op (ACP over a stream, or
	// tmux pipe-pane output), enabling ProviderCapabilities.CanStream.
	ProtocolCapabilityProcStream = "proc.stream"
	// ProtocolCapabilityTTYAttach declares that the executable implements an
	// interactive PTY `attach` connection op, enabling
	// ProviderCapabilities.CanAttachTTY.
	ProtocolCapabilityTTYAttach = "tty.attach"
	// ProtocolCapabilityProvision declares that the executable implements the
	// `provision` op — a box-without-agent `start` that creates+stages the box
	// and runs pre_start but does NOT launch the agent (un-weld B3b). With it
	// declared, the controller provisions via `provision` and then launches the
	// agent itself: through the `launch` op under proc.launch, otherwise by
	// exec-ing `tmux new-session` over the `exec` op (which needs proc.exec and
	// the default tmux carrier). Without a way to launch, the controller uses
	// the welded `start` op (compat). It gates
	// TransportCapabilities.SeparableLaunch.
	ProtocolCapabilityProvision = "proc.provision"
	// ProtocolCapabilityLaunch declares that the executable implements the
	// `launch` op: it starts the start config's command in the box
	// `provision` prepared, replacing a running agent unless the config is
	// fresh_only (then exit 73), and types nothing. With proc.provision it
	// replaces the tmux argv the controller otherwise sends over `exec`, so a
	// pack without tmux in its box can un-weld start; the controller then
	// delivers the config's first turn itself, through the selected carrier.
	ProtocolCapabilityLaunch = "proc.launch"
	// ProtocolCapabilityObserveV1 declares the exec observe contract
	// reconciler v2 reads (PAR-EXEC): the `observe`, `inventory` and
	// `kill-object` ops, `fresh_only` honored on `start` and `provision`, and
	// exit 2 from a declared op read as a failure, never as the unknown-op
	// no-op. With report-attachment it makes an exec runtime v2-ready.
	ProtocolCapabilityObserveV1 = "observe.v1"
	// ProtocolCapabilityServerLifecycle declares that the executable owns a
	// server its boxes run under and implements the `server-stop` op, which
	// gc runs after it stops the city's sessions (`gc stop`, the
	// controller's shutdown) to end that server. It exits 0 only when the
	// server is gone and no session the executable started for the city
	// remains, and 0 again when there is no server (idempotent). With it the
	// exec provider's TeardownServer runs `server-stop`; without it,
	// TeardownServer sends nothing.
	ProtocolCapabilityServerLifecycle = "server-lifecycle"
	// ProtocolCapabilityFSHost declares that the executable's boxes share the
	// controller's host filesystem: they run on the controller's host, as the
	// controller's user, with the controller's view of the filesystem, so the
	// work_dir, HOME and transcript paths gc holds name the same files inside
	// the box. It narrows [ProtocolLocalityLocal], which says only that boxes
	// run on the controller's host (a container on that host is local too, and
	// must not declare fs.host unless it shares that view and user). It is
	// read only through [ProtocolInfo.SharesHostFS], never on its own: with
	// it, gc stages the work dir and runs pre_start and session_setup on the
	// host itself and leaves that work out of the start config.
	ProtocolCapabilityFSHost = "fs.host"
	// ProtocolCapabilityInputOutcome declares that the executable answers
	// the four driving ops (nudge, send-keys, interrupt and clear-scrollback)
	// with a typed input outcome: exit 0 when the input was delivered (one
	// optional stdout line may refine a nudge to delivered_unobserved), and
	// [ExitCodeInputOutcome] with exactly one JSON outcome line naming every
	// other outcome. The words are [InputOutcome]s, each the projection of
	// one runtime sentinel. A gc that does not read the token sees exit 80 as
	// an ordinary failure, so a refusal never reads as delivered.
	ProtocolCapabilityInputOutcome = "input-outcome"
	// ProtocolCapabilityProgramStatus declares that the executable implements
	// the `program-status <name>` op, which answers one JSON object for the
	// root of the session's own agent program, the terminal's state word
	// forwarded unchanged. The exec provider's ProgramStatusProvider reads it
	// under the [session] program_status switch; under on, its idle wait may
	// use it. It grants no idle boundary. A name the pack holds no session
	// under exits 66 ([ExitCodeNoScreen]); a held box whose program exited
	// answers exit 0 with "exited": true. Exit 2 from the declared op fails.
	ProtocolCapabilityProgramStatus = "program-status"
)

// InputOutcome is one word of the input-outcome wire
// ([ProtocolCapabilityInputOutcome]). Each word names exactly one existing
// runtime sentinel ([InputOutcome.Sentinel]); the wire adds no meaning of
// its own.
type InputOutcome string

// The input-outcome words. The two delivered words travel on exit 0, every
// other word on [ExitCodeInputOutcome].
const (
	// InputOutcomeDelivered is input the runtime delivered: nil.
	InputOutcomeDelivered InputOutcome = "delivered"
	// InputOutcomeDeliveredUnobserved is a nudge delivered without the
	// runtime observing the turn start: [ErrNudgeDeliveredUnobserved].
	InputOutcomeDeliveredUnobserved InputOutcome = "delivered_unobserved"
	// InputOutcomeUnconfirmed is a nudge whose submit may or may not have
	// taken: [ErrNudgeDeliveryUnconfirmed].
	InputOutcomeUnconfirmed InputOutcome = "unconfirmed"
	// InputOutcomeNotSent is input that never reached the session and a
	// retry may get past: [ErrNudgeNotSent].
	InputOutcomeNotSent InputOutcome = "not_sent"
	// InputOutcomeRejected is input the runtime will never accept as given:
	// [ErrNudgeRejected].
	InputOutcomeRejected InputOutcome = "rejected"
	// InputOutcomeBusy is a nudge deferred because the session is running a
	// turn its submit would interrupt: [ErrSessionBusy].
	InputOutcomeBusy InputOutcome = "busy"
	// InputOutcomePendingInteraction is a nudge refused because the session
	// waits on an interaction the text would answer:
	// [ErrNudgeRefusedPendingInteraction].
	InputOutcomePendingInteraction InputOutcome = "pending_interaction"
	// InputOutcomeUnavailable is input the runtime could not deliver because
	// it could not reach its backend: [ErrRuntimeUnavailable].
	InputOutcomeUnavailable InputOutcome = "unavailable"
	// InputOutcomeGone is input to a name no running box holds: none holds
	// it, or the box that does is dead (the name held, nothing running in
	// it, as observe reports `dead`): [ErrSessionNotFound].
	InputOutcomeGone InputOutcome = "gone"
)

// inputOutcomeSentinels is the projection: each word and the sentinel it
// names, in wire order.
var inputOutcomeSentinels = []struct {
	word     InputOutcome
	sentinel error
}{
	{InputOutcomeDelivered, nil},
	{InputOutcomeDeliveredUnobserved, ErrNudgeDeliveredUnobserved},
	{InputOutcomeUnconfirmed, ErrNudgeDeliveryUnconfirmed},
	{InputOutcomeNotSent, ErrNudgeNotSent},
	{InputOutcomeRejected, ErrNudgeRejected},
	{InputOutcomeBusy, ErrSessionBusy},
	{InputOutcomePendingInteraction, ErrNudgeRefusedPendingInteraction},
	{InputOutcomeUnavailable, ErrRuntimeUnavailable},
	{InputOutcomeGone, ErrSessionNotFound},
}

// InputOutcomes returns every input-outcome word, in wire order.
func InputOutcomes() []InputOutcome {
	out := make([]InputOutcome, len(inputOutcomeSentinels))
	for i, e := range inputOutcomeSentinels {
		out[i] = e.word
	}
	return out
}

// Known reports whether o is a word of the vocabulary.
func (o InputOutcome) Known() bool {
	for _, e := range inputOutcomeSentinels {
		if e.word == o {
			return true
		}
	}
	return false
}

// Sentinel returns the runtime sentinel o names: nil for
// [InputOutcomeDelivered] and for a word outside the vocabulary.
func (o InputOutcome) Sentinel() error {
	for _, e := range inputOutcomeSentinels {
		if e.word == o {
			return e.sentinel
		}
	}
	return nil
}

// Success reports whether o is a delivered word, the only words an exit 0
// may carry.
func (o InputOutcome) Success() bool {
	return o == InputOutcomeDelivered || o == InputOutcomeDeliveredUnobserved
}

// ProtocolLocalityLocal is the handshake locality of an executable whose
// boxes run on the controller's host. Any other value, or none, reads as
// remote.
const ProtocolLocalityLocal = "local"

// ProtocolInfo is the parsed `protocol` handshake response. The zero
// value is the contract for executables that do not implement the
// handshake: version 0, no optional capabilities.
type ProtocolInfo struct {
	Version      int      `json:"version"`
	Capabilities []string `json:"capabilities,omitempty"`
	// Locality is where the executable's boxes run, when it says:
	// [ProtocolLocalityLocal], or anything else for remote.
	Locality string `json:"locality,omitempty"`
}

// DeclaresLocal reports whether the handshake declared its boxes local to
// the controller's host. An absent or unknown locality is remote.
func (pi ProtocolInfo) DeclaresLocal() bool {
	return pi.Locality == ProtocolLocalityLocal
}

// SharesHostFS reports whether the handshake declared that its boxes share
// the controller's host filesystem and user: locality=local narrowed by
// [ProtocolCapabilityFSHost]. It is the one reader of that token, so
// locality and the token are never checked apart; fs.host without
// locality=local reads as undeclared.
func (pi ProtocolInfo) SharesHostFS() bool {
	return pi.DeclaresLocal() && pi.Has(ProtocolCapabilityFSHost)
}

// SeparableLaunch reports whether the handshake un-welds start: it declared
// [ProtocolCapabilityProvision] and a way for the controller to launch the
// agent in the box, the `launch` op ([ProtocolCapabilityLaunch]) or the
// `exec` op ([ProtocolCapabilityConnectionExec]) driven over the default tmux
// carrier, which [ProtocolCapabilityCarrierOps] rules out. Such a pack's
// first turn is delivered from the queue, bound to the launch identity gc
// records with set-meta, so its metadata ops are required.
func (pi ProtocolInfo) SeparableLaunch() bool {
	if !pi.Has(ProtocolCapabilityProvision) {
		return false
	}
	return pi.Has(ProtocolCapabilityLaunch) ||
		(pi.Has(ProtocolCapabilityConnectionExec) && !pi.Has(ProtocolCapabilityCarrierOps))
}

// Has reports whether the handshake declared the given capability.
func (pi ProtocolInfo) Has(capability string) bool {
	for _, c := range pi.Capabilities {
		if c == capability {
			return true
		}
	}
	return false
}

// Validate checks structural invariants of a parsed handshake.
func (pi ProtocolInfo) Validate() error {
	if pi.Version < 0 {
		return fmt.Errorf("protocol handshake: version %d is negative", pi.Version)
	}
	return nil
}
