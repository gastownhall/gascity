package main

// The storage-class migration: how a city's infrastructure classes move out of
// the work store and into a binding of their own.
//
// A city whose [storage.classes] point graph/sessions/messaging/orders/nudges
// at a non-work binding, while work stays on the reserved `work` binding, still
// holds every one of those beads in the work store until this runs. It copies
// that slice into the binding's bead engine — ids preserved, within-class dep
// topology re-added — then TESTS EQUALITY between source and destination, and
// only then records convergence.
//
// # Destination
//
// The copy lands in the exact database the deployed provider opens, under the
// exact id prefix it opens it with: the provider's own resolver supplies
// <binding root>/graph/beads.sqlite, and config.ReservedClassPrefix supplies
// the reserved namespace it mints in. Neither is spelled here. A migration that
// writes its own idea of the path reports success into a file no runtime
// binding ever opens, which is a worse failure than not running at all — so the
// path and the prefix come from the provider's helper and the shared prefix
// registry rather than from a local join, and they cannot drift apart from what
// the runtime reads.
//
// # Trigger and ordering
//
// The migration is triggered BY the config swap, not the other way around: it
// resolves its destination from [storage.classes] and [storage.bindings], so by
// the time it runs the operator has already pointed the infrastructure classes
// at the binding. The real order is
//
//	operator swaps [storage.classes] → operator runs the command → equality → marker
//
// and not the copy → verify → swap shape a migration usually has. Nothing here
// can own the swap: it observes only post-swap config, so there is no pre-swap
// state left to swap from; gc does not author city.toml; and a process that
// rewrote the operator's storage assignments would be racing config reload for
// ownership of the same file. What this can own — and does — is refusing to
// record convergence for a copy it could not prove.
//
// The consequence is an operator-visible window: between the swap and a proven
// copy, the city is configured to read a binding that does not yet hold its
// infrastructure state. A boot inside that window refuses to start and names
// the command, so no read is ever served from the wrong side of it.
//
// # Boot never migrates
//
// This file performs the move only from the operator command. Boot calls the
// check half — target resolution, convergence read, per-boot containment
// re-check, genesis — and maps what it finds to a verdict; storage_boot.go
// turns a non-serving verdict into a refusal to start.
//
// That split is the whole point. A boot that migrated unattended served
// infrastructure reads AND writes from a binding nothing had proven held the
// city's state, and the first such write made the binding non-empty, which made
// any later revert lossy and left an unstamped row that prepareInfraDestination
// would refuse on every subsequent boot. Detection cannot have that side
// effect, so the copy is not on the boot path at all.
//
// # How the revert instruction is licensed
//
// Pointing [storage.classes] back at "work" is correct on a city that never cut
// over and destructive on one that did.
//
// So the instruction is NOT derived from what a check concluded. Outcomes are
// reachable through many chains — a failed copy, a failed equality check, a
// manifest that would not rename, a marker that would not rename after a copy
// that fully succeeded — and each new chain into an outcome that names the
// revert is a new way to print a destructive instruction. Three rounds of that
// found three chains.
//
// It is derived instead from POSITIVE EVIDENCE about the binding, read after
// the fact by infraBindingHoldsNothing: a binding root this process could
// actually enumerate, holding no marker, no manifest, and a database that
// either does not exist or enumerates empty. That is the condition under which
// reverting can lose nothing, stated as a property of the binding rather than
// of any path. infraMigrationOperatorAdvice appends the revert on that evidence
// alone, so an outcome can suppress the sentence and can never grant it, and a
// chain that has not been thought of yet cannot reach it at all.
//
// The root read is the load-bearing one, and it is what the fourth round of
// this hazard turned on. The other three facts are all absences, and an absence
// only means "nothing is there" when the directory that would hold it was seen.
// A binding root that vanishes wholesale — an unmounted volume taking the
// marker, the manifest and the database with it — makes all three absences read
// true at once, which is how a converged city was offered an instruction that
// would abandon everything on that volume. Absence of everything is not proof
// of emptiness; it is usually proof that nobody looked.
//
// # The source after the marker
//
// Nothing in the work store changes before the marker, so a rollback before
// cutover is a config swap with no data recovery step. That is the whole reason
// equality is a separate, fail-closed stage rather than a side effect of the
// copy.
//
// Past the marker the binding is the only authoritative copy, and the work
// store's rows are cleared (infra_class_clear.go): backed up beside the
// manifest, the backup re-read and proven, and only then removed. Keeping them
// — which this migration did until gc 1.5.1 — left every relocated bead living
// twice under one id, and every reader that reaches the work store first was
// served the frozen copy (#5987).
//
// # Writers, and the stranded-write window
//
// A copy is only as good as the source holding still. Two mechanisms bound
// that, and neither is a byte-lock over the source, because nothing here can
// take one: the source is a store any `bd` or `gc` process can open, so "no
// writer exists" is not a decidable question from inside this file.
//
// The first mechanism is exclusion of the one writer that IS provable. A
// controller serves .gc/controller.sock for its whole life, so a live one
// answers a ping with its PID. infraMigrationForeignControllerPID asks, and a
// foreign answer is a refusal — the copy does not run against a source another
// controller is still writing.
//
// The second mechanism is detection, because the first cannot be complete.
// Any other process — `gc sling`, a mail write, a rig-side `bd` — can add an
// infrastructure bead to the work store without holding anything this migration
// can see. verifyInfraCopy's re-read turns a write landing DURING the copy into
// a refusal, but a write landing between that re-read and the marker rename is
// stranded in the retained source, and the marker would otherwise bless the
// binding as converged and make it invisible forever. So convergence is not
// re-asserted from the marker alone: confirmInfraConvergence re-checks, on
// every later boot, that every infrastructure bead the source still holds is
// readable from the binding. A strand does not become silent — it becomes a
// blocked boot naming the ids, and the beads are still intact in the retained
// source.
//
// The window is therefore not narrowed, which would only make the loss rarer.
// It is closed for the writer that can be excluded, and made loud for the
// writers that cannot.
//
// # What absence from the binding actually means
//
// "The source holds it and the binding does not" is not by itself a strand,
// and reading it as one would defeat the detector. The binding is the live
// infrastructure store after cutover, and its own lifecycle DELETES rows: wisp
// GC hard-deletes the ownership closure of every expired closed workflow root,
// and the mail retention sweep hard-deletes read message wisps. A work store
// that has not been cleared yet (a city migrated by a build that kept its
// source) still holds those rows. So the first wisp GC after cutover leaves
// such a source holding beads the binding will never hold again — an entirely
// correct divergence, which the clear removes. A
// check that called that a strand would fire on every healthy city, and an
// alarm that fires on every healthy city is muted, which is how the real strand
// it exists to catch goes unseen.
//
// The distinction the check needs is "the binding never received this bead"
// versus "the binding received it and its own lifecycle removed it". Neither
// the binding nor the source carries that after the fact — a deleted row leaves
// nothing behind, the provenance stamp goes with it, and the copy's own row is
// gone — so the migration RECORDS it: writeInfraCopyManifest writes the exact
// id set the equality stage proved, beside the marker and before it. Later
// boots read the manifest rather than infer.
//
// Recorded evidence rather than a timestamp cut, deliberately. A creation-time
// cut looks equivalent and is not: the work store truncates CreatedAt to second
// granularity, because its backend persists timestamps at second granularity.
// Cutting on a time therefore cannot separate a bead written just before the
// proof from one written just after, and both misreadings are harmful — one
// invents a strand on a healthy city, the other drops the exact write this
// check exists to name.
//
// # What this cannot see, stated rather than papered over
//
// One residue survives, and it is bounded rather than reported as a strand: a
// bead the copy DID deliver and the binding has since lost to something other
// than its own GC — a wipe, a bad restore, a store bug — is indistinguishable
// from a legitimate GC delete, because both leave the same evidence, which is
// none. Those are counted, not named, and surfaced only as context alongside a
// real strand. Separating them would need the binding to keep tombstones for
// rows its GC deletes, which it does not and should not.
//
// A city converged before the manifest existed has a marker and no manifest.
// That city gets no strand detection — there is nothing to check against — and
// says so rather than pretending either answer.
//
// # Cannot check is not did not converge
//
// Every read this check makes can fail on a perfectly healthy city: a busy
// database, a momentary permission fault, a manifest on a filesystem that
// hiccuped. None of those is evidence about the city. A failed re-check
// therefore reports infraMigrationUncheckable rather than non-convergence, and
// the boot refusal names the failed read instead of claiming the city never
// converged.
//
// What licenses that distinction is the marker. It is durable evidence that a
// copy completed and an equality stage passed, and a store that will not open
// right now does not retract it. Absence of proof is not proof of absence.
//
// This distinction is worth keeping for the diagnosis it gives an operator, but
// it is no longer load-bearing for their data: the revert is licensed by the
// binding's contents, not by which of these two an outcome landed on.
//
// # Genesis cities
//
// A genesis city never migrates, and two independent gates keep it dark. A city
// born on its own infrastructure store — one on an out-of-tree provider, or any
// city with no [storage] at all — does not resolve a migration target and this
// opens nothing. A city whose destination already holds rows this migration did
// not stamp is refused at the destination gate rather than overwritten.
//
// "No [storage] at all" means never configured, not un-configured: a city that
// HAS served a split and then had its section deleted is held by the served-
// binding note at the top of the boot gate, because its infrastructure state is
// in a binding no work-store reader will ever look at.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	sqlitebinding "github.com/gastownhall/gascity/internal/storebinding/sqlite"
)

// infraMigratedMarkerName is the convergence record written at the binding
// root, beside the component directory holding the database. Its presence is
// necessary but not sufficient: see readInfraConvergenceState, which refuses to
// read a marker whose database has since been removed as convergence.
const infraMigratedMarkerName = "infra.migrated"

// infraCopyManifestName is the record of exactly which beads the equality stage
// proved the binding held, keyed by (id, created_at), beside the marker (format
// and reasoning in infra_copy_manifest.go). It is what the
// per-boot containment re-check tests absence against: without it, "the source
// has it and the binding does not" cannot be told apart from the binding's own
// GC doing its job. See "What absence from the binding actually means".
const infraCopyManifestName = "infra.migrated.beads"

// infraRecopyRecordName is the record a stale binding's re-copy writes beside
// the marker before it creates the database, and removes once its own marker
// has landed. Until then the old marker sits over a database the re-copy may
// have only partly written, and the record is what keeps the binding stale
// (readInfraConvergenceState) whether the re-copy pauses, fails or is killed.
const infraRecopyRecordName = "infra.recopying"

// infraMigrationStampKey marks a destination row as one this migration wrote.
// The stamp — not id equality — is what tells a resumable partial attempt apart
// from content the destination owns: the source and destination mint from
// independent id sequences, so a coincidental id collision would otherwise read
// as "ours" and be deleted. Rows the source has are additionally identified by
// id, but the stamp is the necessary condition.
var infraMigrationStampKey = beadmeta.InfraMigratedFromMetadataKey

// infraMigrationClasses is the closed set of classes this migration moves. Work
// is excluded by construction — it stays on the reserved work binding.
var infraMigrationClasses = []config.StorageClass{
	config.StorageClassGraph,
	config.StorageClassSessions,
	config.StorageClassMessaging,
	config.StorageClassOrders,
	config.StorageClassNudges,
}

// infraMigrationOutcome is what one check or one migration attempt concluded.
// The distinction the caller acts on is between a city that was never asked to
// migrate and one that was asked and has not: the first is the normal state of
// every city with no split, the second means the city is configured to read a
// binding that does not hold its infrastructure state.
//
// What an outcome is NOT is the thing that licenses the revert. That is
// derived from the binding — see infraMigrationReport — because an outcome is
// reachable through many chains and every chain is a chance to reach the wrong
// instruction, while the binding's contents are the fact the instruction is
// actually about.
type infraMigrationOutcome int

const (
	// infraMigrationNotConfigured reports a city with no infrastructure split.
	// Nothing was opened, read, or written.
	infraMigrationNotConfigured infraMigrationOutcome = iota
	// infraMigrationConverged reports a city whose infrastructure classes are
	// proven to be readable from the binding — either by this attempt or an
	// earlier one.
	infraMigrationConverged
	// infraMigrationUnconverged reports a configured split this city has not
	// converged: its infrastructure state is still in the work store and no
	// marker records a proven copy.
	//
	// On the boot path it is a refusal that names the operator command. On the
	// command path it is what the attempt failed to achieve, with the reason on
	// stderr.
	infraMigrationUnconverged
	// infraMigrationStranded reports a city that DID converge and has since
	// lost that property: the binding is authoritative, and the retained source
	// holds infrastructure beads it cannot read.
	infraMigrationStranded
	// infraMigrationUncheckable reports a city this check could not decide
	// about: it may hold a proven copy right now, and nothing here proved it
	// does not.
	//
	// It exists because the other two bad outcomes are claims about the city
	// while a failed check is a fact about the check. A busy database, a
	// momentary permission fault, a manifest that could not be read — none of
	// those say the copy never happened.
	infraMigrationUncheckable
	// infraMigrationGenesis reports a configured city with nothing to move: no
	// marker, no infrastructure bead in the source, and a destination this
	// migration may create. Boot creates the binding, records an empty proven
	// copy, and serves from it.
	infraMigrationGenesis
	// infraMigrationBornSplitBlocked reports a city whose binding is served by
	// a provider this build carries no migration discipline for, and whose
	// work store holds infrastructure beads that binding cannot read. Such a
	// binding serves only under the born-split invariant — the work store
	// holds no infrastructure bead at all — and this outcome is that invariant
	// failing, with the ids named.
	infraMigrationBornSplitBlocked
	// infraMigrationGenesisBlocked reports a city whose configuration points
	// the infrastructure classes somewhere other than the binding its served
	// note records. Nothing on this path proves the configured target holds
	// what the served binding holds — genesis's premise that no marker and an
	// empty work store mean nothing exists anywhere is false for such a city —
	// so serving, genesis and migration all refuse until the operator attests
	// by removing the note.
	infraMigrationGenesisBlocked
	// infraMigrationRetained reports a converged city whose work store still
	// holds its retained pre-migration copies: every relocated bead lives
	// under one id in two stores, and every reader that reaches the work store
	// first is served the frozen copy — which re-dispatches finished workflow
	// steps forever (#5987). A city migrated by a build that kept the source
	// is in this state until the operator command clears it, and boot refuses
	// rather than serve it.
	infraMigrationRetained
	// infraMigrationIdentityMismatch reports a converged binding whose marker
	// records a different work store than the one this city now runs on: a
	// reused directory whose .beads was recreated while .gc was kept (B15).
	// Serving it would hand this city another work store's sessions, mail and
	// workflows, so boot and the storage verbs refuse.
	infraMigrationIdentityMismatch
	// infraMigrationBindingCorrupt reports a converged binding whose database
	// SQLite reports as damaged (PRAGMA quick_check, proveInfraBindingPages).
	// Every read that reaches a damaged page fails, so the controller's boot
	// refuses it, and the remedy is the operator's: restore the binding from
	// a snapshot they choose.
	infraMigrationBindingCorrupt
)

// String names the outcome for operator-visible diagnostics and test failures.
func (o infraMigrationOutcome) String() string {
	switch o {
	case infraMigrationNotConfigured:
		return "not-configured"
	case infraMigrationConverged:
		return "converged"
	case infraMigrationUnconverged:
		return "unconverged"
	case infraMigrationStranded:
		return "stranded"
	case infraMigrationUncheckable:
		return "uncheckable"
	case infraMigrationGenesis:
		return "genesis"
	case infraMigrationBornSplitBlocked:
		return "born-split-blocked"
	case infraMigrationGenesisBlocked:
		return "genesis-blocked"
	case infraMigrationRetained:
		return "retained-copies"
	case infraMigrationIdentityMismatch:
		return "identity-mismatch"
	case infraMigrationBindingCorrupt:
		return "binding-corrupt"
	}
	return fmt.Sprintf("infraMigrationOutcome(%d)", int(o))
}

// infraMigrationReport is what one check or attempt concluded AND the evidence
// the operator instruction is derived from. They are separate fields because
// they answer different questions, and three rounds of this hazard came from
// answering the second with the first.
//
// The outcome says what happened. BindingProvenEmpty says whether reverting
// [storage.classes] can lose anything — which is a property of the binding, not
// of any code path that led here. Keying the revert to an outcome made every
// new error chain into that outcome a new way to print a destructive
// instruction; keying it to the binding means a chain cannot reach it at all,
// because the chain is no longer what decides.
//
// It is filled in two halves. The inspection that reaches the verdict fills
// what only it can know — the outcome, and the stranded ids when there are
// any — and its caller completes the target and the binding evidence.
type infraMigrationReport struct {
	// Outcome is what was observed.
	Outcome infraMigrationOutcome
	// Paused is set when the engine stopped at a batch boundary because the
	// run's time budget was spent (infra_copy_engine.go): before the marker
	// the outcome is unconverged, after it retained, and the same command
	// continues.
	Paused *infraEnginePause
	// Stranded holds the sorted ids the stranded outcome found, and is empty
	// for every other outcome. It travels on the report because the refusal
	// has to NAME them: a supervisor records the refusal string and nothing
	// else, so ids carried anywhere but in the message are ids the operator
	// never sees.
	Stranded []string
	// SourceInfra is the census that decided the boot gate's unconverged
	// outcome: the infrastructure-class rows the work store holds, by id and
	// type only. It travels on the report for the same reason Stranded does,
	// so the refusal can say what tripped it. It is empty on every other
	// outcome, and on the operator command's unconverged reports, which carry
	// their own advice.
	SourceInfra []infraCensusRow
	// HeldDifferent holds the ids among Stranded under which the binding
	// holds a different bead, for the same reason: their remedy is not the
	// copy the others take (infraContainmentGap.HeldDifferent).
	HeldDifferent []string
	// PresumedReused holds the ids among Stranded that a legacy manifest
	// lists by a bare id they are younger than (infraContainmentGap.PresumedReused).
	PresumedReused []string
	// Declassifiable maps the ids among Stranded that metadata alone made
	// infrastructure class to the keys an in-place repair unsets
	// (infraContainmentGap.Declassifiable).
	Declassifiable map[string][]string
	// ClearUnfinished marks a stranded city whose last clear of the retained
	// copies did not finish (the cleared note is present and incomplete).
	// With Retained, it is what keeps a stranded city refused: the stranded
	// verdict carries the retained-copies state so a strand cannot hide it.
	ClearUnfinished bool
	// ServedBinding, ServedProvider and ServedNotePath carry the genesis-blocked
	// evidence: which binding this city previously served its infrastructure
	// classes from, under which provider, and the note file whose removal is
	// the operator's attestation. They travel on the report for the same
	// reason Stranded does — the refusal string is the only output recorded.
	ServedBinding  string
	ServedProvider string
	ServedNotePath string
	// Snapshots carries the binding-corrupt evidence: the complete binding
	// snapshots the operator can restore from, per directory, read when the
	// damage was found. It travels on the report for the same reason
	// Stranded does.
	Snapshots []infraBindingSnapshotDir
	// Cleared carries the cleared note on the genesis-blocked refusal of a
	// revert to the work binding after the work store was cleared: the city
	// would start with no infrastructure state, and the refusal names the
	// restore.
	Cleared *infraClearedNote
	// LostCrossEdges names the cross-store edges this city's clears could not
	// keep in the work store. It travels on the report so the operator command,
	// the boot event and `gc storage status` all carry it, not stderr alone.
	LostCrossEdges []string
	// ProvenBeads is the size of the proven-copy manifest a serving verdict
	// rests on, and is set only by the paths that read that manifest to reach
	// their verdict. Zero on every other outcome means the size was not
	// established here, not that the copy is empty — a genesis city's zero is
	// the real answer, and it reaches this field the same way.
	ProvenBeads int
	// Fault is the read that stopped this check from reaching a verdict, and is
	// set only by the uncheckable outcome. It travels on the report for the same
	// reason Stranded does: the refusal string is the only output a supervisor
	// records and the only thing an event subscriber receives, so a fault
	// written to stderr and nowhere else is a fault they cannot see. "The reason
	// is above" is not an answer to a reader holding one line.
	Fault error
	// Transient marks a Fault that is a READ that failed — a work store or
	// binding that would not open or list, a manifest or note that would not
	// read — rather than a verdict about the city. It may clear on the next
	// attempt, so the CLI does not memoize it and the hook's drain fence keeps
	// its fail-open contract for it (hookDrainProbeFailsClosed). A stale
	// marker, a missing manifest or an unresolvable target is not transient.
	Transient bool
	// FaultFromWorkStore is set alongside Transient when Fault's read was of
	// the WORK STORE specifically (classifyInfraContainmentGapLeaving's
	// source, never the binding, the manifest or the cleared note). Slice
	// 2's containment lease needs this one distinction Transient itself
	// does not carry: a transient fault reading the binding or a local file
	// says nothing about whether the work store's rows still match the
	// lease's basis, but a transient fault reading the WORK STORE is a
	// fault in the very read the lease exists to avoid repeating, so a
	// one-shot must not accept a recheck_failing lease resting on one
	// (design doc carry-over 3; faultFromWorkStore).
	FaultFromWorkStore bool
	// Target is the resolved destination the outcome is about. Its zero value
	// belongs to the outcomes that resolved nothing.
	Target infraBindingTarget
	// CheckedAt is when this report's check began, set once by
	// storageBootGate for the boot verdict (before checkInfraClassConvergence
	// or checkBornSplitDiscipline runs) and by strandRecheck.tick for every
	// later one. A containment lease ages from it (containmentLease.TakenAt),
	// never from when the lease is published: the boot lease is published
	// only once CityRuntime.run starts, and the rest of boot in between is
	// age the verdict really has.
	CheckedAt time.Time
	// BindingProvenEmpty is positive evidence, read from the binding itself,
	// that the binding holds nothing a revert would abandon. Its zero value is
	// "not proven", so a path that never establishes it can only ever withhold
	// the revert. Only infraBindingHoldsNothing sets it.
	BindingProvenEmpty bool
	// BindingProbe is the fault that stopped that evidence from being
	// established, or nil. A probe that could not run is not proof of anything,
	// so it withholds the revert — and says why rather than going quiet.
	BindingProbe error
	// Retained holds the sorted ids of the retained work-store copies the
	// retained-copies outcome found, for the refusal to count and sample.
	Retained []string
	// Unrecorded holds the ids among Retained that the clear refuses until
	// recover-stranded records them, so the refusal names that command first
	// (infraContainmentGap.Unrecorded).
	Unrecorded []string
	// Clear is what the operator command's clear pass did, on the paths that
	// ran one.
	Clear infraClearResult
	// basis is the containment basis confirmInfraContainment captures first,
	// before any of its own reads — the stat tuple (or content hash) of
	// everything a later read in this check could possibly depend on, taken
	// before any of them has run. It is empty on a report
	// confirmInfraContainment never produced (not configured, genesis, an
	// identity mismatch from the caller's own hold), on a failed capture
	// (basisErr), and on the boot that back-filled a legacy marker
	// (confirmInfraConvergence); otherwise it is populated on every outcome
	// confirmInfraContainment returns, uncheckable included. Basis presence
	// is therefore NOT what gates publishing a lease for an uncheckable
	// outcome — Outcome itself is (leaseableOutcome, checked by
	// newContainmentLease). basis and basisErr are lowercase, unlike every
	// other field here, on purpose: they are bookkeeping for the containment
	// lease (storage_containment_lease.go), not part of the evidence this
	// struct exists to carry to an operator or an event.
	basis containmentBasis
	// basisErr is why the capture left basis empty: a basis file that would
	// not read, or a marker whose recorded work-store identity contradicts
	// this city's (captureContainmentBasis). Nil whenever the capture
	// succeeded. The strand recheck prints it once per change
	// (strandRecheck.noteBasisCapture), since a report without a basis
	// publishes no lease and one-shot processes then take the full check.
	basisErr error
}

// serving reports whether this outcome leaves the binding safe to route reads
// and writes at. Only two do: a proven copy, and a genesis that had nothing to
// copy and recorded that fact.
func (r infraMigrationReport) serving() bool {
	return r.Outcome == infraMigrationConverged || r.Outcome == infraMigrationGenesis
}

// servesDegraded reports a stranded city whose binding is still safe to serve:
// no stranded id is held by the binding for another bead, so no id resolves to
// two beads. The stranded rows stay invisible to their class readers until
// they are repaired, and the rest of the city serves; the gate says so loudly
// (a storage.binding.stranded event, a warning in every gc process, `gc
// storage status` exit 1, `gc doctor`, and the controller's periodic recheck).
//
// It is deliberately not part of serving(), which callers read as "converged".
//
// Refusing the whole city for one stranded row never fenced the writer that
// strands rows: a raw `bd create` does not consult this gate, while every gc
// worker was refused its claim, close and drain-ack and the controller, which
// checks only at boot, kept dispatching (substrate 2026-11-09). A row the
// binding does not hold is unambiguous: a by-id read misses the binding and
// the work store answers with the only copy. A presumed-reused id is the same,
// since the binding does not hold it either. A held-different id is not — it
// names two beads — so the city still refuses for it.
//
// Retained copies are not part of the degraded case. A work store that still
// holds a frozen copy of a bead the binding owns re-dispatches finished
// workflow steps (#5987), which is a city-wide hazard, so a stranded city that
// also holds retained copies, or whose last clear did not finish, refuses
// exactly as the retained-copies verdict does.
func (r infraMigrationReport) servesDegraded() bool {
	return r.Outcome == infraMigrationStranded && len(r.Stranded) > 0 && len(r.HeldDifferent) == 0 &&
		len(r.Retained) == 0 && !r.ClearUnfinished
}

// leaseableOutcome reports whether this report's Outcome is one a
// containment lease is ever published for: Converged, Genesis, Retained or
// Stranded — a superset of newStrandRecheck's switch, which starts a
// recheck only for Converged, Genesis and Stranded (Retained never gets a
// recheck to begin with, so this set never actually sees it in practice,
// but a lease published once at boot for a Retained verdict is still
// leaseable on its own terms). Every other outcome — notably Uncheckable,
// whose basis stays populated on a standing fault discovered mid-check
// (confirmInfraContainment's comment on its own basis capture) — is a fact
// about the CHECK, not a verdict a one-shot could compare itself against,
// and newContainmentLease rejects it on Outcome alone, independent of
// whether basis happens to be populated.
func (r infraMigrationReport) leaseableOutcome() bool {
	switch r.Outcome {
	case infraMigrationConverged, infraMigrationGenesis, infraMigrationRetained, infraMigrationStranded:
		return true
	default:
		return false
	}
}

// infraStrandedServingLine is the serving verdict `gc storage status` prints
// for a stranded city, in the gate's terms (servesDegraded).
func infraStrandedServingLine(r infraMigrationReport) string {
	switch {
	case r.servesDegraded():
		return fmt.Sprintf("degraded — %d stranded row(s) are invisible to their class readers; the rest of the city serves", len(r.Stranded))
	case len(r.HeldDifferent) > 0:
		return fmt.Sprintf("refused — %d stranded id(s) are held in the binding by a different bead, so an id would name two beads; no routed gc command serves this city until they are resolved", len(r.HeldDifferent))
	case len(r.Retained) > 0 || r.ClearUnfinished:
		return fmt.Sprintf("refused — the work store also holds %d retained cop(ies) of beads the binding owns (or an unfinished clear), which re-dispatch finished work (#5987); no routed gc command serves this city until they are cleared", len(r.Retained))
	default:
		return "refused"
	}
}

// infraStrandedRetainedAdvice names the clear for a stranded city that also
// holds retained copies or an unfinished clear, or "" when it holds neither.
func infraStrandedRetainedAdvice(r infraMigrationReport) string {
	if len(r.Retained) == 0 && !r.ClearUnfinished {
		return ""
	}
	held := fmt.Sprintf("%d retained pre-migration cop(ies) of beads the binding owns (%s)", len(r.Retained), infraStrandedIDList(r.Retained))
	if len(r.Retained) == 0 {
		held = "the residue of a clear that did not finish"
	}
	record := ""
	if len(r.Unrecorded) > 0 {
		record = fmt.Sprintf(" (%s records the %d the copy manifest does not, %s, first)", storageRecoveryInstruction(), len(r.Unrecorded), infraStrandedIDList(r.Unrecorded))
	}
	return fmt.Sprintf(" The work store also still holds %s, which readers that reach it first are served, so finished workflow steps are dispatched again (#5987): the city is refused until they are cleared. Once the stranded rows are handled, clear them with:  %s%s.", held, storageClearInstruction(), record)
}

// infraRevertInstruction is the one sentence that tells an operator to point
// [storage.classes] back at the work binding, and the only place it is spelled.
// It names the evidence in the same breath as the instruction because the
// evidence is the only thing that makes it safe: on a binding holding anything
// at all, this sentence abandons it.
const infraRevertInstruction = "The binding holds no beads, so reverting loses nothing: point [storage.classes] back at %q in city.toml and start again, or resolve the reason above."

// infraMigrationOperatorAdvice returns the operator instruction for one
// migration report, or "" when there is nothing to add.
//
// The outcome selects the SITUATION sentence. It does not select the
// instruction: every bad outcome ends with the same single decision, taken on
// report.BindingProvenEmpty, so there is exactly one place in this program that
// can emit the revert and exactly one fact that licenses it. An outcome can
// suppress the revert (by rendering no advice at all) and can never grant it.
func infraMigrationOperatorAdvice(report infraMigrationReport, logPrefix string) string {
	situation := ""
	switch report.Outcome {
	case infraMigrationUnconverged:
		switch {
		case len(report.SourceInfra) > 0:
			situation = infraUnconvergedCensusAdvice(report, logPrefix)
		case report.BindingProbe != nil:
			// The binding could not be read, so "no marker" is not a fact about
			// this city — it is a fact about a directory nobody could look
			// inside, and an unmounted volume takes the marker away exactly as
			// a city that never cut over never wrote one. So this arm asserts
			// nothing about the city, and it puts the hazard ahead of the
			// remedy: run against a bare mountpoint and the copy lands on the
			// volume that is missing, leaving two divergent infrastructure
			// stores. The command is still named, because the ordinary first
			// cutover reaches exactly this state — a binding root that nothing
			// has created yet — and an operator who knows this city never
			// migrated needs the spelling.
			situation = fmt.Sprintf("%s: [storage.classes] assign %s to binding %q, and this boot could not read that binding: %v. Nothing here says whether this city ever migrated: no convergence marker was found at %s, but an absence read from a directory this boot could not look inside is not evidence. Resolve that first — if %s is a volume that is not mounted, mount it and start again, because copying the retained work store onto a bare mountpoint leaves two divergent infrastructure stores. Boot never migrates. Once this city is known never to have cut over, the copy is:  %s",
				logPrefix, infraMigrationClassList(), report.Target.Binding, report.BindingProbe, report.Target.MarkerPath(), report.Target.Root, storageMigrationCommand)
		default:
			situation = fmt.Sprintf("%s: [storage.classes] assign %s to binding %q, but this city has not migrated onto it: that state still lives in the work store and no convergence marker exists at %s. Boot never migrates. Run:  %s",
				logPrefix, infraMigrationClassList(), report.Target.Binding, report.Target.MarkerPath(), storageMigrationCommand)
		}
	case infraMigrationStranded:
		// The remedy names a command rather than describing one. It used to
		// describe one — "recover them into the binding's database" — and a
		// city that acquired strands was then permanently alarmed with no
		// documented way out, because the migration refuses to re-run and
		// nothing else moved a bead. See infra_class_recover.go for why the
		// repair is a separate, additive verb and not the migration again.
		situation = fmt.Sprintf("%s: this city converged on binding %q, and the retained work store holds %d infrastructure bead(s) the binding does not serve as the bead the work store holds: %s. They are intact in the retained work store. %s%s Re-check with `gc storage status`, which exits zero once none is left.",
			logPrefix, report.Target.Binding, len(report.Stranded), infraStrandedIDList(report.Stranded), infraStrandedAdviceFor(report.Stranded, report.HeldDifferent, report.PresumedReused, report.Declassifiable), infraStrandedRetainedAdvice(report))
	case infraMigrationRetained:
		cause := ""
		if report.Fault != nil {
			cause = fmt.Sprintf(" The last attempt to clear them stopped: %v.", report.Fault)
		}
		held := fmt.Sprintf("its work store still holds %d retained pre-migration cop(ies) of beads the binding now owns (%s). Every reader that reaches the work store first is served those frozen copies, so finished workflow steps are dispatched again and again (#5987).", len(report.Retained), infraStrandedIDList(report.Retained))
		if len(report.Retained) == 0 {
			held = "an earlier clear of its work store's retained copies did not finish, so the cross-store edges of the rows it removed are not settled."
		}
		remedy := fmt.Sprintf("Run `%s`, then clear them — each is backed up and proven before it is removed — with:  %s.", storageStopCommand, storageClearInstruction())
		if len(report.Unrecorded) > 0 {
			remedy = fmt.Sprintf("The copy manifest does not record %d of them (%s) as beads the copy carried, and the clear removes only the copies it records. Run `%s`, record them with:  %s, then clear them all — each is backed up and proven before it is removed — with:  %s.",
				len(report.Unrecorded), infraStrandedIDList(report.Unrecorded), storageStopCommand, storageRecoveryInstruction(), storageClearInstruction())
		}
		situation = fmt.Sprintf("%s: this city converged on binding %q, and %s%s %s",
			logPrefix, report.Target.Binding, held, cause, remedy)
	case infraMigrationUncheckable:
		// The fault is repeated here rather than left on stderr because this
		// sentence is what a supervisor records and what the event carries, and
		// neither of those readers has an "above" to look at. Every producer of
		// this outcome sets it today; the other arm is what a future one that
		// forgets degrades to, and it degrades to the old sentence rather than
		// to a rendered nil.
		if report.Fault != nil {
			situation = fmt.Sprintf("%s: this city's infrastructure binding %q could NOT be verified: %v. Nothing here proved it is safe to serve from.", logPrefix, report.Target.Binding, report.Fault)
		} else {
			situation = fmt.Sprintf("%s: this city's infrastructure binding %q could NOT be verified (reason above), so nothing here proved it is safe to serve from.", logPrefix, report.Target.Binding)
		}
	case infraMigrationBindingCorrupt:
		// A complete sentence of its own: neither canned tail applies, because
		// the binding is the only copy of what it holds and the remedy is a
		// restore of it, never a revert away from it.
		return infraBindingCorruptAdvice(report, logPrefix, "the city is not started")
	case infraMigrationIdentityMismatch:
		situation = fmt.Sprintf("%s: binding %q (%s) belongs to a different work store than this city does: %v. Serving it would hand this city the sessions, messages and workflows of another work store. Restore the work store the binding was converged from, or archive %s and start fresh.",
			logPrefix, report.Target.Binding, report.Target.MarkerPath(), report.Fault, report.Target.Root)
	case infraMigrationBornSplitBlocked:
		// This arm deliberately does NOT name the recovery command. That verb
		// resolves its destination through resolveInfraBindingTarget, which
		// answers only for a binding backed by this build's own bead engine —
		// and this outcome exists precisely because the binding is served by a
		// provider this build carries no migration discipline for. Naming it
		// here would send the operator to a command that refuses.
		// TestBornSplitAdviceDoesNotNameARepairItCannotRun pins that.
		situation = fmt.Sprintf("%s: binding %q is served by a provider this build cannot migrate onto, so it serves only while the work store holds no infrastructure bead — and the work store holds %d: %s. Either an earlier configuration wrote them before this city moved to the split, or a writer without this [storage] configuration is still writing. The named beads are intact in the work store. Recover them into the binding's database with every writer stopped, then delete them from the work store — the work store was never this split's infrastructure source, and the next boot serves once it holds none. This build carries no repair command for that provider; the one it does carry serves only a binding backed by its own bead engine.",
			logPrefix, report.Target.Binding, len(report.Stranded), infraStrandedIDList(report.Stranded))
	case infraMigrationGenesisBlocked:
		if report.Cleared != nil {
			return fmt.Sprintf("%s: this city's work store was cleared of its infrastructure beads into binding %q (%s records it), and [storage.classes] now leave every class on %q. Started this way the city would run with NO infrastructure state: its workflows, sessions, messages, orders and nudges are in that binding, and the pre-cutover rows are in the backup %s. To keep serving the split, point the classes back at %q. %s The fallback is the backup: stop the city, restore it into the work store as described under \"Restoring the work store from the backup\" in the same runbook, and then remove %s as your attestation that the restore is done. Beads written to the binding after the cutover are not in the backup, and that rollback loses them.",
				logPrefix, report.Cleared.Binding, report.ServedNotePath, config.StorageWorkBinding, report.Cleared.Backup, report.Cleared.Binding, storageReverseRollbackAdvice(), report.ServedNotePath)
		}
		if report.ServedProvider == "" {
			// The note exists but could not be read. It is still evidence
			// that some binding served this city's infrastructure classes,
			// so it holds exactly as a readable note would.
			situation = fmt.Sprintf("%s: this city's served-binding note (%s) exists but cannot be read, and an unreadable note must hold exactly as a readable one would: some binding served this city's infrastructure classes, and re-pointing them elsewhere would make every bead written there permanently invisible. Repair or inspect the note; removing it is the operator's attestation that the previously served binding's contents are recovered or deliberately abandoned.",
				logPrefix, report.ServedNotePath)
		} else {
			situation = fmt.Sprintf("%s: this city's infrastructure classes are served from binding %q (provider %q), and this configuration points them somewhere else. Nothing here proves the configured target holds what the served binding holds, so this refuses rather than risk making every bead written there invisible. Verify or recover the served binding's contents first; removing %s is the operator's attestation that they are recovered, still reachable through the new configuration, or deliberately abandoned.",
				logPrefix, report.ServedBinding, report.ServedProvider, report.ServedNotePath)
			// A revert to the work store, of a binding the reverse can copy
			// from: the reverse is the rollback that loses nothing.
			if report.Target.Binding == config.StorageWorkBinding && report.ServedProvider == config.StorageProviderSQLiteBeads {
				situation += " " + storageReverseRollbackAdvice()
			}
		}
		// Neither canned tail applies: the revert grant is evidence about the
		// NEW target and says nothing about the served binding this outcome
		// is protecting, and the do-not-revert tail names the wrong hazard.
		// The withholding is explicit instead.
		return situation + fmt.Sprintf(" Do NOT revert [storage.classes] to %q either: new infrastructure writes would land in the work store while the served binding's contents stay unrecovered.", config.StorageWorkBinding)
	default:
		return ""
	}
	// A city served degraded (a stranded one: servesDegraded) is still
	// serving whichever way the decision goes, so its advice ends on that
	// rather than on "start again". The decision itself is the evidence's,
	// as for every other outcome: a genesis city a raw bd write stranded
	// before anything wrote to the binding holds nothing a revert would lose.
	meanwhile := ""
	if report.servesDegraded() {
		meanwhile = " The rest of the city serves degraded meanwhile."
	}
	if report.BindingProvenEmpty {
		return situation + " " + fmt.Sprintf(infraRevertInstruction, config.StorageWorkBinding) + meanwhile
	}
	because := ""
	if report.BindingProbe != nil {
		because = fmt.Sprintf(" (%v)", report.BindingProbe)
	}
	next := " Resolve the reason above and start again."
	if meanwhile != "" {
		next = meanwhile
	}
	return situation + fmt.Sprintf(" Do NOT revert [storage.classes] to %q: the binding is not provably empty%s, so the revert would abandon every infrastructure bead that exists only there.%s",
		config.StorageWorkBinding, because, next)
}

// infraCensusRow is one infrastructure-class row the boot gate's census found
// in the work store. It holds the id, type and class only: the refusal is
// recorded by supervisors and carried on events, so it never names a title or
// a body.
type infraCensusRow struct {
	ID    string
	Type  string
	Class coordclass.Class
}

// infraCensusOf reduces the census rows to what the refusal may print, sorted
// by id.
func infraCensusOf(rows []beads.Bead) []infraCensusRow {
	out := make([]infraCensusRow, 0, len(rows))
	for _, b := range rows {
		out = append(out, infraCensusRow{ID: b.ID, Type: b.Type, Class: coordclass.ClassifyAt(b, coordclass.CurrentGeneration)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// infraCensusClassNoun is the operator-facing name of each infrastructure
// class in the census breakdown.
func infraCensusClassNoun(c coordclass.Class) string {
	switch c {
	case coordclass.ClassSessions:
		return "sessions"
	case coordclass.ClassMessaging:
		return "mail"
	case coordclass.ClassGraph:
		return "workflow/formula steps"
	case coordclass.ClassOrders:
		return "order runs"
	case coordclass.ClassNudges:
		return "nudges"
	default:
		return c.String()
	}
}

// infraCensusBreakdown renders the census per class, in the classifier's
// declared order, each with its per-type counts:
// "sessions 2 [session 2]; mail 1 [message 1]".
func infraCensusBreakdown(rows []infraCensusRow) string {
	byClass := map[coordclass.Class]map[string]int{}
	for _, r := range rows {
		if byClass[r.Class] == nil {
			byClass[r.Class] = map[string]int{}
		}
		t := r.Type
		if t == "" {
			t = "untyped"
		}
		byClass[r.Class][t]++
	}
	parts := []string{}
	for _, c := range coordclass.Classes() {
		types, ok := byClass[c]
		if !ok {
			continue
		}
		names := make([]string, 0, len(types))
		total := 0
		for t, n := range types {
			names = append(names, t)
			total += n
		}
		sort.Strings(names)
		typed := make([]string, 0, len(names))
		for _, t := range names {
			typed = append(typed, fmt.Sprintf("%s %d", t, types[t]))
		}
		parts = append(parts, fmt.Sprintf("%s %d [%s]", infraCensusClassNoun(c), total, strings.Join(typed, ", ")))
	}
	return strings.Join(parts, "; ")
}

// infraCensusRunbookSection is the runbook section the census refusal points to.
const infraCensusRunbookSection = `docs/runbooks/split-storage-classes.md, "Starting a split city on a store that already has beads"`

// infraUnconvergedCensusAdvice is the unconverged refusal when the boot
// gate's census found infrastructure-class rows in the work store. It leads
// with what tripped the gate — the rows, counted by class and type, with
// sample ids — because "no marker" alone reads as a missing directory to an
// operator whose city has never run. The binding probe, when it failed, stays
// as a secondary line, still ahead of the remedy: on an unmounted volume these
// rows are this city's own retained state and the copy would diverge.
func infraUnconvergedCensusAdvice(report infraMigrationReport, logPrefix string) string {
	rows := report.SourceInfra
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	msg := fmt.Sprintf("%s: the work store holds %d infrastructure bead(s) (%s; ids %s), and no convergence marker exists at %s. [storage.classes] assign %s to binding %q, and a city with no marker starts only over a work store that holds no infrastructure bead; over work beads alone it would have started.",
		logPrefix, len(rows), infraCensusBreakdown(rows), infraStrandedIDList(ids), report.Target.MarkerPath(), infraMigrationClassList(), report.Target.Binding)
	if report.BindingProbe != nil {
		msg += fmt.Sprintf(" This boot also could not read that binding: %v. A binding root nothing has created yet is the normal state before a first start, but an absence read from a directory this boot could not look inside is not evidence: if %s is a volume that is not mounted, mount it and start again, because copying the retained work store onto a bare mountpoint leaves two divergent infrastructure stores.",
			report.BindingProbe, report.Target.Root)
	}
	msg += fmt.Sprintf(" A city that has never run has no infrastructure state of its own, so for a new city these rows come from ANOTHER city, or an older single-store city, that used this store. If this city IS that older city adding [storage] (or its successor, and that city will never run again), run `%s`. It copies these rows into binding %q and then DELETES them from the work store, so run it only if no other city, on this machine or any other, uses this store: this command cannot see a city on another machine. Otherwise start this city on a store without them (an empty or work-only project); one store per city. Boot never migrates. See %s.",
		storageMigrationCommand, report.Target.Binding, infraCensusRunbookSection)
	return msg
}

// infraMigrationClassList names the classes this migration moves, in the order
// they are declared, for operator-facing text.
func infraMigrationClassList() string {
	names := make([]string, 0, len(infraMigrationClasses))
	for _, class := range infraMigrationClasses {
		names = append(names, class.String())
	}
	return strings.Join(names, "/")
}

// openInfraMigrationSource opens the work store the infrastructure beads are
// copied out of. Overridden by tests. Inside a maintenance window
// (storage_maintenance.go) it takes the window's configuration and native
// transport, and records the lane the open took.
var openInfraMigrationSource = func(cityPath string) (beads.Store, error) {
	cfg, transport := migrationWindowOpen(cityPath)
	result, err := openStoreResultAtForCityWithConfig(cityPath, cityPath, cfg, gate.ModeUnset, false, false, false, transport)
	if err != nil {
		return nil, err
	}
	if transport != nil {
		recordMigrationLane(cityPath, result.Diagnostic)
	}
	return result.Store, nil
}

// openInfraDestination opens the binding's Beads engine at the component path
// and under the reserved id prefix the deployed provider uses. It is not a test
// seam: a stubbed destination would let the migration pass while writing
// somewhere no runtime binding reads, which is the exact defect this opener
// exists to prevent, so tests exercise the production opener at a temporary
// binding root.
//
// The handle is deliberately unfenced — it is the pinned-id fence's own escape
// hatch, and the migration copies ids in verbatim. Every id-pinning create
// through it must go through CreateWithForeignID: importInfraSnapshot here and
// the stranded-row recovery (infra_class_recover.go) are the two sanctioned
// callers, and a plain Create here would pin an out-of-namespace id with
// nothing left to refuse it. The handle's other writes pin no ids and stay
// outside the exemption — prepareInfraDestination's clearing deletes and
// infraCopyDepEdge's edge rows.
func openInfraDestination(target infraBindingTarget) (beads.Store, error) {
	prefix, err := infraBindingIDPrefix()
	if err != nil {
		return nil, err
	}
	return beads.OpenSQLiteStore(target.Dir, beads.WithSQLiteStoreIDPrefix(prefix))
}

// openInfraBindingReadOnly opens the same binding openInfraDestination writes
// to, strictly read-only. It is the opener for every reach into the binding
// that only looks at it — the rule, not a list, because a command is read-only
// with respect to a store only if ALL of its opens of that store are: `gc
// storage status` reaches the binding three times in one invocation
// (infraBindingCensus, reportBindingRelics, and classifyInfraContainmentGap),
// and one writer among them is enough to checkpoint. `gc storage preflight`
// reaches it through the census and infraDestinationPreflightRefusal. A new
// read added to either command belongs here too.
//
// These commands are documented read-only and they run against a LIVE city — a
// deploy gate may run either as often as it likes while a controller is serving
// the database. Reaching the binding through the migration's writer opener would
// leave that contract resting on what the writer opener happens to do today
// rather than on what the connection is able to do: a read-write connection
// CAN checkpoint the WAL on close, which rewrites the main database and the
// -wal of a store something else is serving, with zero logical writes. A
// mode=ro connection cannot take the write lock, so it can neither mutate a row
// nor checkpoint, and every file the binding already had stays byte-identical
// across open/read/close (beads.WithSQLiteStoreReadOnly).
//
// What it does leave behind, on a binding nothing else has open, is the -wal
// and -shm pair SQLite materializes to read a WAL-mode database: a connection
// that cannot take the write lock cannot remove them on close either. On the
// case that motivates this opener — a city whose controller is serving the
// binding — both are already on disk and held open, so there is nothing to add
// and nothing to remove. Removing them is the writer opener's ability, and the
// way it removes them is the checkpoint above.
//
// The id prefix stays on: it is the namespace the sequence floor is recovered
// under, and a diagnostic that read a different one would be reporting on a
// store the runtime does not serve.
//
// infraBindingHoldsNothing reads the binding too and deliberately keeps the
// writer opener. It is not a diagnostic run against a live city: its two
// callers are the migration itself, holding the guard with the fleet stopped,
// and the boot gate, which is about to open the binding read-write to serve it.
//
// Read-only requires the database to already exist and never creates the
// parent directory. Every caller establishes that before reaching this point,
// one of two ways: the census and the preflight refusal stat target.Database
// themselves and return when it is absent, and reportBindingRelics and
// classifyInfraContainmentGap are reached only past a
// readInfraConvergenceState gate that returned
// infraConvergenceMarked, which is precisely "the marker exists AND the
// database is present". That is the same precondition infraBindingHoldsNothing
// states for its own reason: opening for write CREATES the database, and a
// report that created the store it was asked about would leave one behind on a
// city that never cut over.
func openInfraBindingReadOnly(target infraBindingTarget) (beads.Store, error) {
	prefix, err := infraBindingIDPrefix()
	if err != nil {
		return nil, err
	}
	return beads.OpenSQLiteStore(target.Dir, beads.WithSQLiteStoreReadOnly(), beads.WithSQLiteStoreIDPrefix(prefix))
}

// infraBindingIDPrefix is the reserved id prefix the deployed binding provider
// serves the infrastructure classes under, shared by both binding openers so a
// read cannot resolve a different namespace than the write it is checking.
func infraBindingIDPrefix() (string, error) {
	prefix, ok := config.ReservedClassPrefix(config.BeadClassGraph)
	if !ok || prefix == "" {
		return "", fmt.Errorf("no reserved id prefix is registered for the %q class", config.BeadClassGraph)
	}
	return prefix, nil
}

// infraMigrationRename is the atomic publish step shared by the copy manifest
// and the convergence marker. Overridden by tests.
//
// It is a seam rather than a direct os.Rename call because the failure it can
// have — a rename that does not land after the copy AND the equality stage have
// both passed, leaving a fully populated binding with no record of it — is the
// state that produced the third round of the revert hazard, and no arrangement
// of the filesystem reproduces it: every way to make a rename onto the marker
// path fail also makes that path stat as present, which sends the boot down the
// already-converged branch instead of the one under test.
var infraMigrationRename = os.Rename

// infraMigrationForeignControllerPID reports the PID of a controller other than
// this process that is live on the city, or 0 when none answers.
//
// This process is excluded by PID rather than trusted to be absent: the
// standalone path starts its own controller socket before it calls
// newCityRuntime, so an unfiltered ping would return our own PID and the
// migration would refuse on its own liveness. A PID that is not ours is
// another controller, and it is writing.
//
// The ping is the seam rather than the whole answer, so the self-exclusion —
// the part that is easy to get backwards and impossible to notice, because
// getting it wrong makes every standalone boot refuse — is itself under test.
func infraMigrationForeignControllerPID(cityPath string) int {
	pid := infraMigrationControllerPing(cityPath)
	if pid == os.Getpid() {
		return 0
	}
	return pid
}

// infraMigrationControllerPing reports the PID serving the city's controller
// socket, or 0 when nothing answers. Overridden by tests.
var infraMigrationControllerPing = controllerAlive

// infraStrandedIDsReported caps how many stranded ids the operator message
// names before it summarizes the rest. The count is the alarm; the ids are the
// starting point for recovering them by hand.
const infraStrandedIDsReported = 5

// infraStrandedIDList renders stranded ids for an operator message: the first
// infraStrandedIDsReported by id, then a count of the rest. One spelling, so
// the stderr report and the refusal that carries the ids cannot drift apart.
func infraStrandedIDList(ids []string) string {
	if len(ids) <= infraStrandedIDsReported {
		return strings.Join(ids, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(ids[:infraStrandedIDsReported], ", "), len(ids)-infraStrandedIDsReported)
}

// infraBindingTarget names the resolved destination of an infra split.
type infraBindingTarget struct {
	// Binding is the [storage.bindings.<name>] key every infrastructure class selects.
	Binding string
	// Root is the canonical binding root, the configured path with every
	// symlink resolved.
	Root string
	// Dir is the canonical component directory the database lives in — what
	// beads.OpenSQLiteStore is handed.
	Dir string
	// Database is the canonical database file the runtime binding opens.
	Database string
}

// MarkerPath returns the convergence marker for this target.
func (t infraBindingTarget) MarkerPath() string {
	return filepath.Join(t.Root, infraMigratedMarkerName)
}

// ManifestPath returns the proven-copy manifest for this target.
func (t infraBindingTarget) ManifestPath() string {
	return filepath.Join(t.Root, infraCopyManifestName)
}

// RecopyRecordPath returns the record of a stale binding's unfinished re-copy
// for this target.
func (t infraBindingTarget) RecopyRecordPath() string {
	return filepath.Join(t.Root, infraRecopyRecordName)
}

// resolveInfraBindingTarget reports the binding that owns all five
// infrastructure classes. ok=false with no error means the city is not
// configured for the split; an error means it is configured and the destination
// could not be resolved, which is a refusal rather than a reason to run dark.
//
// The split is recognized only in its whole form: work on the reserved work
// binding, and all five infrastructure classes on one shared non-work binding
// backed by the built-in bead engine. A partial or per-class fan-out is not a
// shape this migration can converge — the five classes are one bead scope
// reached through one set of adapters, not five — so it is reported as
// not-configured rather than half-migrated, and storage_boot.go refuses to
// serve it rather than routing part of it.
func resolveInfraBindingTarget(cityPath string, cfg *config.City) (infraBindingTarget, bool, error) {
	if cfg == nil || cityPath == "" {
		return infraBindingTarget{}, false, nil
	}
	storage := cfg.EffectiveStorage()
	if storage.Classes.Work != config.StorageWorkBinding {
		return infraBindingTarget{}, false, nil
	}
	name := storage.Classes.BindingFor(infraMigrationClasses[0])
	if name == "" || name == config.StorageWorkBinding {
		return infraBindingTarget{}, false, nil
	}
	for _, class := range infraMigrationClasses[1:] {
		if storage.Classes.BindingFor(class) != name {
			return infraBindingTarget{}, false, nil
		}
	}
	binding, ok := storage.Bindings[name]
	if !ok || binding.Provider != config.StorageProviderSQLiteBeads {
		return infraBindingTarget{}, false, nil
	}
	path := binding.Path
	if path == "" {
		path = config.DefaultSQLiteStoragePath
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cityPath, path)
	}
	// The provider's own resolver, not a local join: the destination has to be
	// the file the runtime binding opens, canonicalized the same way, or the
	// copy lands in an orphan database.
	database, err := sqlitebinding.GraphPath(path)
	if err != nil {
		return infraBindingTarget{}, false, fmt.Errorf("resolving the destination of binding %q: %w", name, err)
	}
	dir := filepath.Dir(database)
	return infraBindingTarget{
		Binding:  name,
		Root:     filepath.Dir(dir),
		Dir:      dir,
		Database: database,
	}, true, nil
}

// checkInfraClassConvergenceWith decides, without moving a single bead,
// whether a city may serve its infrastructure classes from the binding its
// config names. It returns both what it concluded and the evidence the
// operator instruction is derived from.
//
// The two are computed by different code deliberately. The verdict can be
// reached through many chains; the evidence is then read from the binding
// afterwards, by one function that looks at nothing else. So no chain — present
// or future — can talk the boot path into naming the revert: the chain decides
// what happened, and the binding decides what the operator is told to do about
// it.
//
// Nothing here writes to the source, and the only thing it may write to the
// destination is a genesis city's empty proven copy and marker, which record
// that a city with nothing to move has nothing to move. That is the zero-row
// degenerate of the copy the operator command performs, not a copy of its own.
//
// opts threads down to confirmInfraConvergenceWith (design doc §4.4, slice
// 2): the one place a lease can short-circuit the work-store read. Only the
// CLI funnel ever sets opts.lease; every other caller passes the zero value.
func checkInfraClassConvergenceWith(cityPath string, cfg *config.City, logPrefix string, stderr io.Writer, opts storageBootGateOpts) infraMigrationReport {
	target, ok, err := resolveInfraBindingTarget(cityPath, cfg)
	if err != nil {
		// The destination did not resolve, so there is no binding to read
		// anything off — neither the marker that says whether this city cut
		// over nor the rows that say whether a revert would lose them. The
		// zero-value report stands, and it withholds the revert.
		fmt.Fprintf(stderr, "%s: storage class migration: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
		return infraMigrationReport{Outcome: infraMigrationUncheckable, Fault: err}
	}
	if !ok {
		return infraMigrationReport{Outcome: infraMigrationNotConfigured}
	}
	report := inspectInfraConvergenceWith(cityPath, target, logPrefix, stderr, opts)
	report.Target = target
	if report.Outcome == infraMigrationBindingCorrupt {
		// The revert evidence is read off the binding, which is damaged; the
		// advice for this outcome never offers the revert.
		return report
	}
	report.BindingProvenEmpty, report.BindingProbe = infraBindingHoldsNothing(target)
	return report
}

// inspectInfraConvergenceWith maps what the binding and the source say to a
// verdict, as the inspection half of a report: the outcome and, when the
// binding has stranded writes, the ids the refusal must name. opts threads
// down to confirmInfraConvergenceWith for the one state (a marked marker)
// that ever reaches it — every caller but the CLI funnel passes the zero
// value, which is the no-lease behavior this function always had before
// slice 2 (design doc §4.4, §4.5).
//
// The marker is read first, once, because it decides which instruction a later
// failure is allowed to carry: the revert is safe on a city that never
// converged and destroys a city that did. A city with a marker gets its
// convergence re-proved; a city without one is either a genesis (nothing to
// move, so it is admitted and recorded) or a city whose infrastructure state is
// still in the work store, which is the refusal that names the command.
func inspectInfraConvergenceWith(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer, opts storageBootGateOpts) infraMigrationReport {
	say := func(err error) infraMigrationReport {
		outcome := infraMigrationUncheckable
		fmt.Fprintf(stderr, "%s: storage class migration: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
		// The fault rides along so the outcome that could not decide can say what
		// stopped it, wherever that outcome is later rendered.
		return infraMigrationReport{Outcome: outcome, Fault: err}
	}

	if blocked, ok := servedBindingNoteHold(cityPath, target.Binding, config.StorageProviderSQLiteBeads, target.Database); ok {
		return blocked
	}

	state, err := inspectInfraConvergenceState(target)
	if err != nil {
		report := say(err)
		report.Transient = isTransientStoreFault(err)
		return report
	}
	switch state {
	case infraConvergenceMarked:
		if opts.proveBindingPages {
			if err := proveInfraBindingPages(target, logPrefix, stderr); err != nil {
				if errors.Is(err, beads.ErrSQLiteCorrupt) {
					return infraBindingCorruptReport(cityPath, target, err)
				}
				report := say(err)
				report.Transient = isTransientStoreFault(err)
				return report
			}
		}
		return confirmInfraConvergenceWith(cityPath, target, logPrefix, stderr, opts)
	case infraConvergenceStale:
		// A marker recording another work store holds first: the re-copy the
		// remedy below names would carry that store's rows into this city
		// and rewrite the marker so the mismatch no longer shows (B15).
		if _, _, hold := markerWorkStoreIdentityHold(cityPath, target, logPrefix, stderr); hold != nil {
			return *hold
		}
		// The marker's claim about the past still holds, so this is not a city
		// that never converged and the revert stays withheld by the marker the
		// evidence probe can still see. Its claim about the present does not
		// hold, and only the operator command may act on that.
		return say(fmt.Errorf("%s claims convergence but %s; the binding cannot serve until it is repaired with:  %s",
			target.MarkerPath(), infraStaleCause(target), infraStaleBindingRemedy(target)))
	}

	// No marker. Either this city has infrastructure beads in the work store —
	// in which case only the operator command may move them — or it has none,
	// which is a genesis: the copy would move zero rows, prove equality
	// vacuously, and record it. Doing exactly that here costs nothing and is
	// what lets a brand-new city with a [storage] section start.
	//
	// Unless the work store was cleared into this binding: then an empty work
	// store is the expected state of a converged city, and a missing marker
	// means the binding is not where it should be.
	if err := infraClearedNoteHold(cityPath, target); err != nil {
		return say(err)
	}
	// A census that could not run says nothing about whether this city
	// migrated, so its failures are uncheckable — never "has not migrated
	// onto it" — and transient when they are store I/O.
	source, err := openInfraMigrationSource(cityPath)
	if err != nil {
		report := say(fmt.Errorf("opening the work store to census infrastructure beads: %w", err))
		report.Transient = isTransientStoreFault(err)
		return report
	}
	defer closeBeadStoreHandle(source) //nolint:errcheck // best-effort close
	rows, err := readInfraSnapshot(source)
	if err != nil {
		report := say(fmt.Errorf("censusing the work store for infrastructure beads: %w", err))
		report.Transient = isTransientStoreFault(err)
		return report
	}
	if len(rows) > 0 {
		return infraMigrationReport{Outcome: infraMigrationUnconverged, SourceInfra: infraCensusOf(rows)}
	}
	if err := inspectInfraGenesis(cityPath, target); err != nil {
		report := say(err)
		// The genesis race (another process created the binding at the same
		// moment) clears on the next attempt, which serves from the winner's.
		report.Transient = errors.Is(err, errInfraGenesisRace) || isTransientStoreFault(err)
		return report
	}
	return infraMigrationReport{Outcome: infraMigrationGenesis}
}

// inspectInfraGenesis is the genesis the boot gate's inspection records: a
// seam, so a test can stand in the race.
var inspectInfraGenesis = recordInfraGenesis

// recordInfraGenesis admits and records a city that has nothing to migrate: it
// creates the destination, refuses it if anything else already owns rows there,
// and writes the empty proven copy and the marker in that order.
//
// The manifest is empty rather than absent on purpose. An absent manifest turns
// the per-boot containment re-check off for the city's whole life; an empty one
// says "the copy delivered nothing, because there was nothing", which is the
// truth and keeps the strand detector armed from the first boot.
func recordInfraGenesis(cityPath string, target infraBindingTarget) error {
	destination, err := openInfraDestination(target)
	if err != nil {
		return infraGenesisOpenFailure(target, err)
	}
	if _, err := prepareInfraDestination(destination, nil); err != nil {
		_ = closeBeadStoreHandle(destination)
		return err
	}
	if err := closeBeadStoreHandle(destination); err != nil {
		return fmt.Errorf("closing binding %q at %s: %w", target.Binding, target.Database, err)
	}
	if err := writeInfraCopyManifest(target, nil); err != nil {
		return err
	}
	current, err := currentWorkStoreIdentity(cityPath)
	if err != nil {
		return err
	}
	return writeInfraMigratedMarker(target, current)
}

// infraGenesisOpenFailure explains a destination that would not open during
// genesis.
//
// One of its shapes is a race rather than a fault: two processes boot the same
// genesis city at the same moment, both find no marker and nothing to move, and
// both create the same database. The loser's driver reports a table that
// already exists, which as a bare error tells an operator nothing about what
// happened or what to do — and what to do is nothing, because the winner
// records the empty proven copy the loser was about to record.
//
// The race is recognized by the driver's own "already exists" text: the store's
// opener wraps a driver error and neither side of that boundary carries a
// sentinel for it. Text matching degrades safely here — an unrecognized race
// falls through to the plain open failure, which is loud rather than silent.
// errInfraGenesisRace marks the genesis race in infraGenesisOpenFailure.
var errInfraGenesisRace = errors.New("genesis race")

// infraGenesisRaceError is the genesis race's error: its message is the
// explanation, and errors.Is matches errInfraGenesisRace.
type infraGenesisRaceError struct{ err error }

func (e infraGenesisRaceError) Error() string        { return e.err.Error() }
func (e infraGenesisRaceError) Unwrap() error        { return e.err }
func (e infraGenesisRaceError) Is(target error) bool { return target == errInfraGenesisRace }

func infraGenesisOpenFailure(target infraBindingTarget, err error) error {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "already exists") {
		return infraGenesisRaceError{fmt.Errorf("another process created binding %q at %s at the same moment as this one, and this boot lost the race: %w. Nothing was lost — the process that won records the empty proven copy this city needs. Start the city again and it will serve from the binding the winner created", target.Binding, target.Database, err)}
	}
	return fmt.Errorf("creating binding %q at %s: %w", target.Binding, target.Database, err)
}

// infraBindingHoldsNothing reports POSITIVE evidence that reverting
// [storage.classes] to the work binding would abandon nothing, by reading the
// binding rather than by reasoning about how this boot got here.
//
// Four facts, all read from the binding root, and all four required:
//
//   - The binding root exists, is a directory, and this process can enumerate
//     it. This one comes first because it is what makes the other three mean
//     anything: they are all statements about absence, and absence is only
//     evidence when the place the thing would be is somewhere this boot could
//     look. See infraBindingRootEnumerable.
//   - No convergence marker. A marker is the binding's own record that it has
//     been in service, and a binding that has been in service may hold writes
//     the retained source never saw — including on a volume that is not
//     mounted right now, which is why a missing database does not overrule a
//     present marker.
//   - No copy manifest. The manifest is written before the marker, so a
//     manifest with no marker is a cutover that got as far as a proven copy.
//     The rows are in the binding even though nothing recorded convergence.
//   - The database holds no beads: either the file does not exist within that
//     readable root, so nothing can be reading or writing it, or it opens and
//     enumerates empty.
//
// Any error is not proof and is returned rather than swallowed: false with a
// cause withholds the revert AND tells the operator which read failed.
func infraBindingHoldsNothing(target infraBindingTarget) (bool, error) {
	if err := infraBindingRootEnumerable(target.Root); err != nil {
		return false, err
	}
	for _, record := range []struct{ what, path string }{
		{"convergence marker", target.MarkerPath()},
		{"copy manifest", target.ManifestPath()},
	} {
		present, err := infraPathExists(record.path)
		if err != nil {
			return false, fmt.Errorf("reading the binding %s %s: %w", record.what, record.path, err)
		}
		if present {
			return false, nil
		}
	}
	present, err := infraPathExists(target.Database)
	if err != nil {
		return false, fmt.Errorf("reading the binding database %s: %w", target.Database, err)
	}
	if !present {
		return true, nil
	}
	// Opened only when the file is already there. Opening would create it, and
	// a probe that creates the database it is asked about would be answering
	// its own question.
	store, err := openInfraDestination(target)
	if err != nil {
		return false, fmt.Errorf("opening the binding %q at %s: %w", target.Binding, target.Database, err)
	}
	defer closeBeadStoreHandle(store) //nolint:errcheck // best-effort close
	rows, err := store.List(beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		return false, fmt.Errorf("listing the binding %s: %w", target.Database, err)
	}
	return len(rows) == 0, nil
}

// infraBindingCensus counts what the binding holds right now, without creating
// it.
//
// The retained source cannot answer whether a cutover landed: the migration
// copies and keeps, so the source census reads the same before and after a
// successful one. The manifest cannot answer it either — it records what the
// copy was proven to deliver at cutover, which is the past. Only the binding's
// own count says what is being served today, and the two diverge the moment
// anything writes to or reaps from the binding.
//
// The root read comes first, exactly as it does in the evidence probe, and for
// the same reason. "The database file is not there" is only a count of zero if
// the directory that would hold it was observed; an unmounted volume takes the
// database away with the whole root, so a confident "binding: 0 held now" would
// be the same positive-looking absence the probe exists to refuse — handed this
// time to a human deciding whether a cutover landed. The caller renders the
// fault in place of the number rather than a number nobody could take.
//
// Below a readable root, an absent database is zero rather than an error: a
// city that never cut over has nothing in a binding that is not there, and the
// count says so instead of failing. The stat is also what makes the read-only
// open below legal, since that opener requires the file to already exist.
func infraBindingCensus(target infraBindingTarget) (int, error) {
	if err := infraBindingRootEnumerable(target.Root); err != nil {
		return 0, err
	}
	present, err := infraPathExists(target.Database)
	if err != nil {
		return 0, fmt.Errorf("reading the binding database %s: %w", target.Database, err)
	}
	if !present {
		return 0, nil
	}
	store, err := openInfraBindingReadOnly(target)
	if err != nil {
		return 0, fmt.Errorf("opening the binding %q at %s: %w", target.Binding, target.Database, err)
	}
	defer closeBeadStoreHandle(store) //nolint:errcheck // best-effort close
	rows, err := store.List(beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		return 0, fmt.Errorf("listing the binding %s: %w", target.Database, err)
	}
	return len(rows), nil
}

// infraBindingRootEnumerable reports whether this boot could look inside the
// binding root at all, and is the precondition on every absence read under it.
//
// The distinction it draws is "I looked and there is nothing there" versus "I
// could not look". Every other fact the evidence probe reads is an absence — no
// marker, no manifest, no database — and an absence is only evidence when the
// directory that would hold it was itself observed. If the root vanishes
// wholesale, an unmounted volume takes the marker, the manifest AND the
// database away together, so all three absences read true at once and a
// converged city looks indistinguishable from one that never cut over. That is
// the exact shape of the fourth round of the revert hazard: three positive-
// looking facts, all of them artifacts of the same missing directory.
//
// So a root that is missing, is not a directory, or cannot be enumerated is
// reported as a fault. The evidence stays unproven, the revert is withheld, and
// the operator is told which read failed rather than being handed an
// instruction derived from a directory nobody could see.
//
// # What this does and does not separate
//
// It separates "the binding is not here right now" from "the binding is here
// and holds nothing". It does NOT separate every genesis city from every
// unmounted one, and the residue is stated rather than papered over:
//
//   - A city that never cut over and never opened its destination has no root,
//     because openInfraDestination — the only thing that creates it — never
//     ran. That city now gets "cannot check" instead of the revert. It is the
//     safe answer and it is recoverable: resolving the named reason lets the
//     next boot open the destination, which creates the root, which makes the
//     evidence readable.
//   - A bare mountpoint that is present, world-readable and empty is
//     indistinguishable from a genesis root that was created and never written.
//     Both are a readable empty directory, and nothing on either says which. A
//     mountpoint whose permissions keep this process out is caught here; one
//     that does not is not. Closing that residue needs evidence outside the
//     binding — a fact about the city rather than about the volume — which this
//     migration deliberately does not keep.
func infraBindingRootEnumerable(root string) error {
	info, err := os.Stat(root)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the binding root %s does not exist, which reads the same whether this city never cut over or its binding is not mounted right now", root)
	}
	if err != nil {
		return fmt.Errorf("reading the binding root %s: %w", root, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("the binding root %s is not a directory, so nothing under it could be read", root)
	}
	// Stat answers whether the root is there; only a read answers whether this
	// process can see what is in it. A directory it cannot enumerate reports
	// every path under it as absent.
	if _, err := os.ReadDir(root); err != nil {
		return fmt.Errorf("listing the binding root %s: %w", root, err)
	}
	return nil
}

// runInfraClassMigration is the migration proper, run from the operator command
// against an already resolved destination: it converges the binding or refuses,
// and reports which as the inspection half of a report.
//
// The marker is written only after copy AND equality both succeed, so a city
// that has never carried one has not proven convergence — which is the whole
// content of infraMigrationUnconverged. A failure on a city that DOES carry a
// marker says nothing of the kind, so it reports infraMigrationUncheckable
// instead. The marker is read up front, once, for exactly that reason.
//
// Nothing here decides what the operator is told to DO. This function's job is
// to say what happened and why, on stderr; the revert is decided from the
// binding afterwards, by infraBindingHoldsNothing.
func runInfraClassMigration(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer) infraMigrationReport {
	return runInfraClassMigrationFrom(cityPath, target, infraMigrationFromWork, logPrefix, stderr)
}

// infraMigrationSource names where a copy reads the infrastructure slice from.
type infraMigrationSource int

const (
	// infraMigrationFromWork copies out of the city work store: the cutover,
	// and the re-copy of a stale binding whose work store was never cleared.
	infraMigrationFromWork infraMigrationSource = iota
	// infraMigrationFromBackup re-copies a stale binding from the
	// retained-source backup a clear wrote, because the work store no longer
	// holds the slice.
	infraMigrationFromBackup
)

// runInfraClassMigrationFrom is runInfraClassMigration with the copy's source
// stated. Every path that ends converged ends with the work store cleared of
// the retained copies (see infra_class_clear.go): a fresh copy clears right
// after its marker, and a converged city that still holds them — one migrated
// by a build that kept the source, or a clear that was interrupted — is cleared
// on the re-run.
func runInfraClassMigrationFrom(cityPath string, target infraBindingTarget, from infraMigrationSource, logPrefix string, stderr io.Writer) infraMigrationReport {
	say := func(outcome infraMigrationOutcome, err error) infraMigrationReport {
		fmt.Fprintf(stderr, "%s: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
		// The fault rides along so the outcome that could not decide can say what
		// stopped it, wherever that outcome is later rendered.
		return infraMigrationReport{Outcome: outcome, Fault: err}
	}

	// A served-binding note naming any other binding is a hold on this whole
	// command: a copy of the work store's slice would bless a destination
	// that silently omits everything the served binding holds. The note's
	// removal is the operator's attestation, checked before anything opens.
	if blocked, ok := servedBindingNoteHold(cityPath, target.Binding, config.StorageProviderSQLiteBeads, target.Database); ok {
		return blocked
	}

	// The operator command, not the gate: Transient (which only the gate's
	// drain-fence and memo decisions read) is not set here.
	state, err := readInfraConvergenceState(target)
	if err != nil {
		return say(infraMigrationUncheckable, err)
	}

	// A city with no marker has not proven it ever served from the binding, so
	// a failure here is a claim about the city: it is not converged. A city
	// that has one converged at some point — that fact is durable, and it does
	// not become false because this attempt could not re-read a store — so its
	// failures are reported as facts about the check instead.
	fail := func(err error) infraMigrationReport {
		if state == infraConvergenceAbsent {
			return say(infraMigrationUnconverged, err)
		}
		return say(infraMigrationUncheckable, err)
	}

	backedUp, err := infraPathExists(target.RetainedBackupPath())
	if err != nil {
		return say(infraMigrationUncheckable, fmt.Errorf("reading the retained-source backup: %w", err))
	}
	if from == infraMigrationFromBackup && state != infraConvergenceStale {
		return say(infraMigrationUncheckable, fmt.Errorf("--%s re-copies only a binding whose database is gone (a convergence marker at %s with no %s), or one whose re-copy has not finished (%s beside the marker); this binding is in neither state, so nothing was copied", storageFromBackupFlag, target.MarkerPath(), target.Database, target.RecopyRecordPath()))
	}

	switch state {
	case infraConvergenceMarked:
		report := confirmInfraConvergence(cityPath, target, logPrefix, stderr)
		// The clear refuses every copy the manifest does not record, so a city
		// holding one is told to record it first instead (the retained-copies
		// advice names recover-stranded).
		//
		// A city already converged and cleared gets the id floor too: one a
		// build without the floor cleared has none (S5 §8.2). This path
		// removes nothing, so a floor that cannot be set is a warning, not a
		// stop: the rerun goes on to the served-binding note and the
		// relowering it is the only way to finish.
		if report.Outcome == infraMigrationConverged {
			if err := reserveInfraCityIDs(cityPath, target, logPrefix, stderr); err != nil {
				fmt.Fprintf(stderr, "%s: WARNING: this city has converged, but the id floor of its work store could not be set: %v. Nothing was removed and this run carries on; until the floor is set, bd can mint an id the copy carried into the binding. Set it, then check with `gc storage repair-sequence --%s`\n", logPrefix, err, storageIDFloorFlag) //nolint:errcheck // best-effort stderr
			}
			return report
		}
		if report.Outcome != infraMigrationRetained || len(report.Unrecorded) > 0 {
			return report
		}
		return clearInfraRetainedCopiesReport(cityPath, target, report.ProvenBeads, logPrefix, stderr)
	case infraConvergenceStale:
		// Re-copying for a work store the marker does not name would carry
		// another store's rows (a retained backup holds the old store's) and
		// rewrite the marker with this store's identity (B15).
		if _, _, hold := markerWorkStoreIdentityHold(cityPath, target, logPrefix, stderr); hold != nil {
			return *hold
		}
		// A restore under way owns the binding: a re-copy would race it, or
		// copy over the database it is installing.
		if err := infraRestoreRecopyRefusal(target); err != nil {
			return say(infraMigrationUncheckable, err)
		}
		if backedUp && from == infraMigrationFromWork {
			// The work store's copies were cleared into the backup, so a re-copy
			// from it would rebuild a binding holding only what was written to
			// the work store since — and the marker would bless it.
			return say(infraMigrationUncheckable, fmt.Errorf("%s claims convergence but %s, and this city's retained work-store copies were cleared into %s. Re-copying from the work store would rebuild an empty binding; re-copy from the backup instead:  %s",
				target.MarkerPath(), infraStaleCause(target), target.RetainedBackupPath(), storageRecopyFromBackupInstruction()))
		}
		fmt.Fprintf(stderr, "%s: %s claims convergence but %s; re-running the copy\n", //nolint:errcheck // best-effort stderr
			logPrefix, target.MarkerPath(), infraStaleCause(target))
	}

	if state == infraConvergenceAbsent {
		if err := infraClearedNoteHold(cityPath, target); err != nil {
			return say(infraMigrationUncheckable, err)
		}
	}

	// The one writer exclusion this can prove. A source another controller is
	// still writing cannot be copied provably, so a foreign controller is a
	// refusal before anything opens.
	if pid := infraMigrationForeignControllerPID(cityPath); pid != 0 {
		return fail(fmt.Errorf("controller PID %d is live on this city; while it runs, any writer may change the work store, and a copy proven against a moving source proves nothing. Stop it (gc stop) and run this again", pid))
	}

	var source beads.Store
	// The classifier generation the new manifest records. A copy out of the
	// work store selects with the current classifier. The backup holds exactly
	// the rows the clear selected under the manifest being replaced, so a
	// re-copy of it covers that generation's scope and no more: recording the
	// current one would strand every row a later widening reclassified, which
	// the clear left in the work store (infra_copy_manifest.go).
	generation := coordclass.CurrentGeneration
	if from == infraMigrationFromBackup {
		replaced, recorded, err := readInfraCopyManifestRecord(target)
		if err != nil {
			return fail(err)
		}
		generation = coordclass.GenerationLegacy
		if recorded {
			generation = replaced.Generation
		}
		source, err = openInfraBackupSource(target)
		if err != nil {
			return fail(fmt.Errorf("opening the retained-source backup: %w", err))
		}
	} else {
		source, err = openInfraMigrationSource(cityPath)
		if err != nil {
			return fail(fmt.Errorf("opening work store: %w", err))
		}
		defer closeBeadStoreHandle(source) //nolint:errcheck // best-effort close
	}

	// A stale binding's re-copy records itself before it creates the
	// database: from the first batch until its own marker lands, the old
	// marker sits over a database holding only part of the copy, and the
	// record is what keeps every reader of the state seeing it stale — boot
	// refuses it, a rerun resumes it, and nothing clears against it — however
	// this run ends.
	if state == infraConvergenceStale {
		if err := writeInfraRecopyRecord(target, from); err != nil {
			return fail(err)
		}
	}
	writer, err := openInfraDestination(target)
	if err != nil {
		return fail(fmt.Errorf("opening binding %q at %s: %w", target.Binding, target.Database, err))
	}
	// The abort path. The success path closes the writer explicitly, before the
	// equality stage, and clears it so this does not run twice.
	defer func() { _ = closeBeadStoreHandle(writer) }()

	rows, all, err := readInfraSnapshotRows(source, coordclass.CurrentGeneration)
	if err != nil {
		return fail(err)
	}
	allIDs := infraRowIDs(all)
	// paused is fail for the engine stopping at a boundary on the time budget:
	// the same outcome, and the pause the operator command renders.
	paused := func(err error) infraMigrationReport {
		report := fail(err)
		var pause *infraEnginePause
		if errors.As(err, &pause) {
			report.Paused = pause
		}
		return report
	}
	// Both halves run before the destination is touched, so a refused city can
	// re-run from empty once the payload can be carried. The destination half
	// has to be here rather than left to infraCopyDepEdge: by the time the
	// import writes its first edge, prepareInfraDestination has already deleted
	// the rows an interrupted earlier attempt stamped.
	plan, err := infraSourceEdgePayloadRefusal(source, rows, allIDs)
	if err != nil {
		return fail(migrationWindowPayloadRefusal(cityPath, err))
	}
	// The edges that cross the boundary (D9), decided before the destination
	// is touched: a refused shape writes nothing.
	//
	// Every edge hold the boundary plan cannot carry is judged before the
	// refusal returns, so one refusal names them all. The holds bd keeps in a
	// carried bead's status are no refusal: they cross as parked holds
	// (infraCarryParkedHold).
	if err := infraCopyHoldsRefusal(cityPath, nil, &plan, all, from == infraMigrationFromBackup); err != nil {
		return fail(err)
	}
	var annotations []string
	if plan.blind != "" {
		annotations = append(annotations, infraManifestPayloadBlindPrefix+plan.blind)
		fmt.Fprintf(stderr, "%s: the work store is a %s store, whose protocol carries no dependency payload, so its edges are copied carrying none\n", logPrefix, plan.blind) //nolint:errcheck // best-effort stderr
	}
	if err := infraDestinationEdgePayloadRefusal(writer, plan.carrying); err != nil {
		return fail(err)
	}
	if err := infraEngineCrashPoint("plan"); err != nil {
		return fail(err)
	}
	prepared, err := prepareInfraDestination(writer, &plan)
	if err != nil {
		return fail(err)
	}
	if prepared.stamped > 0 {
		fmt.Fprintf(stderr, "%s: resuming: kept %d of %d stamped row(s) an earlier run copied that still equal the work store; the rest are deleted, and copied again where the work store still holds them\n", logPrefix, len(prepared.kept)-len(prepared.gates), prepared.stamped) //nolint:errcheck // best-effort stderr
	}
	if err := infraEngineCrashPoint("prepare"); err != nil {
		return fail(err)
	}
	imported, err := importInfraSnapshot(writer, plan, prepared, infraEngineClockFor(cityPath))
	if err != nil {
		return paused(err)
	}
	// Equality is proven against the database, not against the connection that
	// just wrote it. Closing the writer first is what makes the proof about
	// durable bytes: a handle that is still open can answer out of state the
	// file does not carry, and the runtime binding opens the file.
	if err := closeBeadStoreHandle(writer); err != nil {
		return fail(fmt.Errorf("closing binding %q at %s after the copy: %w", target.Binding, target.Database, err))
	}
	writer = nil
	proven, gates, err := verifyInfraCopy(func() (beads.Store, error) { return openInfraDestination(target) }, source, plan)
	if err != nil {
		return fail(fmt.Errorf("equality check: %w", err))
	}
	for _, g := range gates {
		annotations = append(annotations, infraManifestGatePrefix+g.ID)
	}
	if err := infraEngineCrashPoint("verify"); err != nil {
		return fail(err)
	}
	// Before the marker, so a marker never exists without the manifest that
	// makes its convergence claim re-checkable.
	// Each id with its created_at, so a later row that reuses the id is never
	// mistaken for the one copied (see infra_copy_manifest.go). The snapshot
	// is the right source for it: the equality stage just proved the source
	// still holds exactly these rows.
	if err := writeInfraCopyManifestRecord(target, proven, infraManifestRecordCreated(nil, rows, proven), generation, annotations...); err != nil {
		return fail(err)
	}
	if err := infraEngineCrashPoint("manifest"); err != nil {
		return fail(err)
	}
	current, err := currentWorkStoreIdentity(cityPath)
	if err != nil {
		return fail(err)
	}
	if err := writeInfraMigratedMarker(target, current); err != nil {
		return fail(err)
	}
	// The new marker speaks for the binding now. The record comes off whether
	// or not this run wrote it: a record outliving its marker would hold a
	// converged binding stale.
	if err := removeInfraRecopyRecord(target); err != nil {
		return fail(err)
	}
	if err := infraEngineCrashPoint("marker"); err != nil {
		return fail(err)
	}
	fmt.Fprintf(stderr, "%s: infrastructure classes migrated to %s (%d beads copied)\n", //nolint:errcheck // best-effort stderr
		logPrefix, target.Database, imported)
	for _, g := range gates {
		fmt.Fprintf(stderr, "%s: %s waits on open work %s through cross-store gate %s\n", logPrefix, g.Owner, g.Blocker, g.ID) //nolint:errcheck // best-effort stderr
	}
	// The manifest's size rather than the import count: the manifest is what
	// every later verdict re-reads, so reporting anything else here would make
	// the cutover's own event disagree with every boot that follows it.
	//
	// Past the marker the binding is authoritative, so the work store's copies
	// are cleared now. A failure here leaves a converged city holding them,
	// which boot refuses with the command that finishes the job — this one.
	return clearInfraRetainedCopiesReport(cityPath, target, len(proven), logPrefix, stderr)
}

// clearInfraRetainedCopiesReport runs the clear on a converged city and maps
// what it did to the report the operator command renders.
func clearInfraRetainedCopiesReport(cityPath string, target infraBindingTarget, provenBeads int, logPrefix string, stderr io.Writer) infraMigrationReport {
	// The id floor first (S5 §8.2): once the clear removes the carried rows,
	// nothing in the work store remembers their ids, and bd would mint them
	// again. A floor that cannot be set stops the run before anything goes.
	if err := reserveInfraCityIDs(cityPath, target, logPrefix, stderr); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
		retained, _ := infraRetainedIDs(cityPath, target)
		return infraMigrationReport{Outcome: infraMigrationRetained, Retained: retained, Fault: err}
	}
	result, err := clearRetainedInfraCopiesFn(cityPath, target, stderr)
	if err != nil {
		var unproven *infraUnprovenSourceRows
		if errors.As(err, &unproven) {
			fmt.Fprintf(stderr, "%s: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
			return infraMigrationReport{Outcome: infraMigrationStranded, Stranded: unproven.IDs, Clear: result}
		}
		fmt.Fprintf(stderr, "%s: clearing the retained work-store copies: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
		retained, _ := infraRetainedIDs(cityPath, target)
		report := infraMigrationReport{Outcome: infraMigrationRetained, Retained: retained, Fault: err, Clear: result}
		var pause *infraEnginePause
		if errors.As(err, &pause) {
			report.Paused = pause
		}
		return report
	}
	fmt.Fprintf(stderr, "%s: %s\n", logPrefix, describeInfraClear(result)) //nolint:errcheck // best-effort stderr
	// Removing the slice is history a Dolt work store keeps (ga-3xxr0o).
	// Compaction reclaims it and ends AS OF recovery from before the clear,
	// so it is the operator's call, never automatic.
	if result.Cleared > 0 && infraWorkStoreIsManagedDolt(cityPath) {
		fmt.Fprintf(stderr, "%s: the work store's Dolt history still holds the %d cleared row(s); once you no longer need AS OF recovery from before the clear, run `gc dolt compact` to reclaim it\n", logPrefix, result.Cleared) //nolint:errcheck // best-effort stderr
	}
	return infraMigrationReport{Outcome: infraMigrationConverged, ProvenBeads: provenBeads, Clear: result, LostCrossEdges: result.LostCrossEdges}
}

// infraWorkStoreIsManagedDolt reports whether the city's work store lives in
// the city's managed Dolt server, the store `gc dolt compact` compacts. Tests
// replace it.
var infraWorkStoreIsManagedDolt = func(cityPath string) bool {
	return scopeStoreLivesInTheCitysManagedDolt(cityPath, cityPath)
}

// reserveInfraCityIDs raises the city work store's id floor past every id
// the binding's copy manifest records as carried (storage_id_floor.go), and
// says what it did. A city with no recorded manifest has nothing to reserve.
// It is idempotent; the "floor" boundary follows it.
func reserveInfraCityIDs(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer) error {
	manifest, recorded, err := readInfraCopyManifestRecord(target)
	if err != nil || !recorded {
		return nil //nolint:nilerr // the clear and the convergence check refuse an unreadable manifest themselves
	}
	floor, err := reserveCityIDs(cityPath, sortedMapKeys(manifest.IDs))
	if err != nil {
		return err
	}
	if floor.Floor > 0 || floor.Skipped != "" {
		fmt.Fprintf(stderr, "%s: %s\n", logPrefix, floor) //nolint:errcheck // best-effort stderr
	}
	return infraEngineCrashPoint("floor")
}

// clearRetainedInfraCopiesFn is the clear the operator command runs. Tests
// replace it to build a city exactly as a build that retained its source left
// it — the state every repair path starts from.
var clearRetainedInfraCopiesFn = clearRetainedInfraCopies

// infraRetainedIDs lists the work store's retained copies against the manifest,
// best-effort, for a refusal to name.
func infraRetainedIDs(cityPath string, target infraBindingTarget) ([]string, error) {
	manifest, recorded, err := readInfraCopyManifestRecord(target)
	if err != nil || !recorded {
		return nil, err
	}
	source, err := openInfraMigrationSource(cityPath)
	if err != nil {
		return nil, err
	}
	defer closeBeadStoreHandle(source) //nolint:errcheck // best-effort close
	rows, err := readInfraSnapshotAt(source, manifest.Generation)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, b := range rows {
		if manifest.ReadsCarried(b) {
			ids = append(ids, b.ID)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// infraConvergenceState is what the binding root says about whether this city
// has ever cut over. It is read before anything else runs, because it decides
// which instruction a later failure is allowed to carry: the revert is safe on
// a city that never converged and destroys a city that did.
type infraConvergenceState int

const (
	// infraConvergenceAbsent reports no marker: this city has never converged,
	// and its infrastructure state is still readable from the retained source.
	infraConvergenceAbsent infraConvergenceState = iota
	// infraConvergenceMarked reports a marker whose database is present — a
	// city that converged and is being served from the binding.
	infraConvergenceMarked
	// infraConvergenceStale reports a marker whose database is gone, or whose
	// re-copy has not finished. The city converged at some point, so the
	// marker's claim about the past still holds; only its claim about the
	// present does not.
	infraConvergenceStale
)

// readInfraConvergenceState reports whether an earlier boot already converged
// this city, and whether the marker it found is stale.
//
// The marker alone is not the answer. It sits at the binding root while the
// data sits in the component directory below it, so removing the database — a
// wipe, a restore, a hand-edit — leaves a marker that would otherwise bless an
// empty destination as migrated. A marker with no database is reported stale
// and the copy runs again; the destination is empty, so it simply re-converges.
//
// Nor is the database the answer once that re-copy has started: it creates
// the database before its first batch, and until its own marker lands the old
// marker sits over a database holding only what the re-copy wrote so far. The
// re-copy record (infraRecopyRecordName) says so, and a marker with a record
// beside it is stale whatever the database holds, so a re-copy that paused,
// failed or was killed is resumed, never served or cleared against. A
// snapshot restore's record (infra.restoring) holds it stale the same way.
//
// An error is never a state. Neither a marker that could not be read nor a
// database that could not be stat'ed says the city failed to converge, and the
// caller treats both as undecided rather than as absence.
// inspectInfraConvergenceState is the marker-state read the boot gate's
// inspection makes: a seam, so a test can stand in a read that times out.
var inspectInfraConvergenceState = readInfraConvergenceState

func readInfraConvergenceState(target infraBindingTarget) (infraConvergenceState, error) {
	marked, err := infraPathExists(target.MarkerPath())
	if err != nil {
		return infraConvergenceAbsent, fmt.Errorf("reading the convergence marker: %w", err)
	}
	if !marked {
		return infraConvergenceAbsent, nil
	}
	recopying, err := infraPathExists(target.RecopyRecordPath())
	if err != nil {
		return infraConvergenceAbsent, fmt.Errorf("reading the re-copy record: %w", err)
	}
	if recopying {
		return infraConvergenceStale, nil
	}
	// A restore holds the binding stale the same way, from before it copies
	// until its new database is in place: a gc that boots meanwhile must not
	// write to a database about to be moved aside (storage_snapshot_restore.go).
	restoring, err := infraPathExists(target.RestoreRecordPath())
	if err != nil {
		return infraConvergenceAbsent, fmt.Errorf("reading the restore record: %w", err)
	}
	if restoring {
		return infraConvergenceStale, nil
	}
	present, err := infraPathExists(target.Database)
	if err != nil {
		return infraConvergenceAbsent, fmt.Errorf("reading the binding database %s: %w", target.Database, err)
	}
	if present {
		return infraConvergenceMarked, nil
	}
	return infraConvergenceStale, nil
}

// infraStaleCause says what makes a marked binding stale, for a message: a
// re-copy whose record is still present, or a database that is gone.
func infraStaleCause(target infraBindingTarget) string {
	if cause, restoring := infraRestoreStaleCause(target); restoring {
		return cause
	}
	recopying, err := infraPathExists(target.RecopyRecordPath())
	switch {
	case err != nil:
		return fmt.Sprintf("%s is gone or only partly re-copied (the re-copy record %s cannot be read: %v)", target.Database, target.RecopyRecordPath(), err)
	case recopying:
		return fmt.Sprintf("the re-copy into %s that %s records has not finished", target.Database, target.RecopyRecordPath())
	default:
		return target.Database + " is gone"
	}
}

// writeInfraRecopyRecord records that a stale binding's re-copy is under way,
// before the re-copy creates the database, unless an earlier run of it already
// did: the record names the command that finishes it, and the time it began.
func writeInfraRecopyRecord(target infraBindingTarget, from infraMigrationSource) error {
	present, err := infraPathExists(target.RecopyRecordPath())
	if err != nil {
		return fmt.Errorf("reading the re-copy record: %w", err)
	}
	if present {
		return nil
	}
	finish := storageClearInstruction()
	if from == infraMigrationFromBackup {
		finish = storageRecopyFromBackupInstruction()
	}
	line := fmt.Sprintf("re-copy of binding %s into %s under way since %s; until its marker lands the binding is stale. Finish it with `%s`", target.Binding, target.Database, time.Now().UTC().Format(time.RFC3339), finish)
	if err := writeRigImportRecord(target.RecopyRecordPath(), line); err != nil {
		return fmt.Errorf("recording the re-copy of %s at %s: %w", target.Database, target.RecopyRecordPath(), err)
	}
	return nil
}

// removeInfraRecopyRecord removes the re-copy record once a marker has landed.
// A record that is not there is already removed.
func removeInfraRecopyRecord(target infraBindingTarget) error {
	if err := os.Remove(target.RecopyRecordPath()); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("removing the re-copy record %s: %w", target.RecopyRecordPath(), err)
	}
	syncInfraDir(target.Root)
	return nil
}

// confirmInfraConvergence re-proves a city an earlier boot already converged.
//
// The marker records that the binding once held the source's infrastructure
// slice. It cannot record that it still does, and the gap matters in exactly
// the case the copy could not fence: a write that landed in the retained source
// between the equality re-read and the marker rename is absent from the
// binding, and every read after cutover routes past it. Left at the marker,
// that bead is invisible forever. Re-checking containment on each boot is what
// makes it loud instead.
//
// Containment, not equality: the binding legitimately grows after cutover with
// beads the source never had, so only the source-to-binding direction is a
// defect. And within that direction, only the beads the proven copy never
// carried are a defect — the binding's own GC hard-deletes rows the retained
// source keeps forever, so absence is classified against the recorded copy
// manifest rather than taken at face value. What that can and cannot separate
// is set out at the top of this file.
//
// Every way this re-check can fail is a fact about the check, not about the
// city. The city on this path converged: its marker and its database are both
// present and it is being served from the binding. So a re-check that cannot
// run degrades — infraMigrationUncheckable, naming the fault — instead of
// reporting the city unconverged and handing it the revert, which is the one
// instruction that would abandon everything written since cutover.
func confirmInfraConvergence(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer) infraMigrationReport {
	return confirmInfraConvergenceWith(cityPath, target, logPrefix, stderr, storageBootGateOpts{})
}

// confirmInfraConvergenceWith is confirmInfraConvergence, consulting a
// controller-served containment lease (design doc §4.4, slice 2) before
// paying for confirmInfraContainment's own work-store read, when opts.lease
// asks for it.
//
// Every per-process hold still runs first and unconditionally —
// markerWorkStoreIdentityHold above all: the recheck that publishes leases
// never runs it (it has no marker to hold against; storage_boot.go's
// strandRecheck), so a work store recreated out from under a converged
// marker must be caught here, by THIS process's own identity read, before
// the lease is ever reached (design review R11, carry-over 2). The lease is
// then consulted only when the marker records an identity (storeRecorded):
// a legacy marker takes the full check regardless of opts, which is also
// what back-fills the identity below.
//
// A one-shot whose lease is not accepted does not go straight to its own
// full check either: sharedContainmentReport first offers it the verdict the
// last one-shot full check left, under the same acceptance discipline, and
// otherwise lets one one-shot at a time run the full check
// (storage_containment_shared_verdict.go). Every hold above has run by then,
// exactly as for the lease.
func confirmInfraConvergenceWith(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer, opts storageBootGateOpts) infraMigrationReport {
	storeRecorded, current, hold := markerWorkStoreIdentityHold(cityPath, target, logPrefix, stderr)
	if hold != nil {
		return *hold
	}
	if opts.lease && storeRecorded {
		leased, answer, ok := leasedContainmentReport(cityPath, target)
		if ok {
			return leased
		}
		return sharedContainmentReport(cityPath, target, logPrefix, stderr, answer)
	}
	report := confirmInfraContainment(cityPath, target, logPrefix, stderr)
	if report.Outcome == infraMigrationConverged && !storeRecorded && !current.empty() {
		// A legacy marker, back-filled once by the first boot that proved
		// containment against this work store, under the migration guard so
		// it cannot race a migration rewriting the marker. A guard someone
		// else holds, or a failed write, only leaves the marker legacy for
		// the next boot to try again.
		if err := backfillMarkerWorkStoreIdentityGuarded(cityPath, target, current); err != nil {
			fmt.Fprintf(stderr, "%s: recording the work-store identity in %s: %v\n", logPrefix, target.MarkerPath(), err) //nolint:errcheck // best-effort stderr
		} else {
			// report.basis was captured before this rewrite (confirmInfraContainment
			// captures first thing, ahead of this caller's own backfill), so its
			// Marker stamp names the marker as it was before the identity line.
			// The basis is re-captured instead, and kept only when the back-fill
			// is provably the one thing that changed since the check's own
			// capture (rebasedContainmentBasis); otherwise it is dropped, and
			// newContainmentLease skips publishing this once. Keeping it is what
			// lets this very boot seed a lease (publishBootContainmentLease):
			// one-shots consult a lease only once the marker records an identity,
			// which from now on it does.
			report.basis = rebasedContainmentBasis(cityPath, target, report.basis)
		}
	}
	return report
}

// markerWorkStoreIdentityHold reads the work-store identity a convergence
// marker recorded and this city's current one, and holds the binding when the
// recorded one names another work store (identity-mismatch). It holds in
// every state that has a marker: a converged binding must not be served to a
// recreated work store, and a stale one must not be re-copied for it, since
// the re-copy rewrites the marker with this store's identity and the mismatch
// would be gone. An identity file that cannot be read says nothing about
// which work store this is: the binding is uncheckable (a standing refusal
// naming the file), never "a different work store". recorded is false for a
// legacy marker, which records no identity and contradicts nothing.
func markerWorkStoreIdentityHold(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer) (recorded bool, current workStoreIdentity, hold *infraMigrationReport) {
	recordedStore, recorded, err := readMarkerWorkStoreIdentity(target.MarkerPath())
	if err != nil {
		report := reportUncheckableConvergence(target, logPrefix, stderr, err)
		return false, workStoreIdentity{}, &report
	}
	current, err = currentWorkStoreIdentity(cityPath)
	if err != nil {
		report := reportUncheckableConvergence(target, logPrefix, stderr, err)
		return false, workStoreIdentity{}, &report
	}
	if recorded {
		if why := workStoreIdentityMismatch(recordedStore, current); why != "" {
			fmt.Fprintf(stderr, "%s: %s: %s\n", logPrefix, target.MarkerPath(), why) //nolint:errcheck // best-effort stderr
			return true, current, &infraMigrationReport{Outcome: infraMigrationIdentityMismatch, Fault: errors.New(why)}
		}
	}
	return recorded, current, nil
}

// confirmInfraContainment is confirmInfraConvergence's containment re-check,
// with its containment basis captured ahead of every read the check makes.
// Boot and the split preflight run it once markerWorkStoreIdentityHold has
// found that the marker's work-store identity does not contradict this city;
// the strand recheck runs it without that hold, and its basis capture is
// what keeps the lease it publishes off a contradicting work store
// (captureContainmentBasis).
//
// The capture is a step of its own, before checkInfraContainment reads
// anything — the manifest (which may itself read the marker, for a legacy
// manifest's bound), the work store, the binding or the cleared note — so a
// basis can never stamp a manifest or marker rewritten mid-check and then
// agree with a one-shot's later re-check that read the rewritten one too
// (design doc §4.1 F2). A failed capture does not fail the check: the basis
// is purely advisory (the lease it feeds is never consulted for a refusal,
// design doc §1), so the report keeps the error (basisErr) beside an empty
// basis and is simply not published as a lease. newContainmentLease also
// rejects any Outcome but Converged, Genesis, Retained or Stranded outright,
// so the basis an uncheckable report keeps is never published either way.
func confirmInfraContainment(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer) infraMigrationReport {
	basis, basisErr := captureContainmentBasis(cityPath, target)
	report := checkInfraContainment(cityPath, target, logPrefix, stderr)
	report.basis, report.basisErr = basis, basisErr
	return report
}

// checkInfraContainment is the containment re-check itself: it reads the
// copy manifest, classifies the work store's infrastructure rows against the
// binding (classifyInfraContainmentGap) and reads the cleared note, and
// reports what they show. confirmInfraContainment is its only caller.
func checkInfraContainment(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer) infraMigrationReport {
	manifest, recorded, err := readInfraCopyManifestRecord(target)
	if err != nil {
		return reportUncheckableConvergence(target, logPrefix, stderr, err)
	}
	if !recorded {
		// No manifest, no check. Every absence from the binding would have to be
		// guessed at, and both guesses are wrong: calling them strands blocks a
		// healthy garbage-collected city forever, calling them GC hides the one
		// write this exists to name. Say which it is instead.
		fmt.Fprintf(stderr, "%s: %s converged before %s was recorded, so stranded-write detection is OFF for this city. Nothing distinguishes a bead the copy never carried from one the binding's own GC has since collected. Re-converge the binding to restore the check.\n", //nolint:errcheck // best-effort stderr
			logPrefix, target.Database, target.ManifestPath())
		return infraMigrationReport{
			Outcome: infraMigrationUncheckable,
			Fault: fmt.Errorf("%s converged before %s was recorded, so stranded-write detection is off for this city; re-converge the binding to restore the check",
				target.Database, target.ManifestPath()),
		}
	}
	gap, err := classifyInfraContainmentGap(cityPath, target, manifest)
	if err != nil {
		return reportUncheckableConvergence(target, logPrefix, stderr, err)
	}
	if len(gap.Stranded) == 0 {
		note, notePresent, err := readInfraClearedNote(cityPath)
		if err != nil {
			return reportUncheckableConvergence(target, logPrefix, stderr, err)
		}
		if len(gap.Retained) > 0 || (notePresent && !note.Complete) {
			return infraMigrationReport{Outcome: infraMigrationRetained, Retained: gap.Retained, Unrecorded: gap.Unrecorded, ProvenBeads: manifest.Len(), LostCrossEdges: note.LostCrossEdges}
		}
		return infraMigrationReport{Outcome: infraMigrationConverged, ProvenBeads: manifest.Len(), LostCrossEdges: note.LostCrossEdges}
	}
	// The removed-since count is context for reading the strand, not a second
	// alarm: on a city whose wisp GC has run it is large and entirely expected,
	// which is why it is never reported on its own.
	residue := ""
	if gap.RemovedSinceCutover > 0 {
		residue = fmt.Sprintf(" (a further %d bead(s) the copy did deliver are no longer in the binding, which is what the binding's own GC does to expired closed wisps and read mail; they are not counted as stranded)", gap.RemovedSinceCutover)
	}
	// What to DO about it is not decided here. This names the defect; the single
	// revert decision (infraMigrationOperatorAdvice, on evidence read from the
	// binding) is what follows it.
	fmt.Fprintf(stderr, "%s: %d infrastructure bead(s) in the retained work store are not recorded as carried by the proven copy, and the converged binding %s does not serve them as the beads the work store holds: %s%s. They are intact in the work store. %s\n", //nolint:errcheck // best-effort stderr
		logPrefix, len(gap.Stranded), target.Database, infraStrandedIDList(gap.Stranded), residue, infraStrandedAdviceFor(gap.Stranded, gap.HeldDifferent, gap.PresumedReused, gap.Declassifiable))
	note, notePresent, err := readInfraClearedNote(cityPath)
	if err != nil {
		return reportUncheckableConvergence(target, logPrefix, stderr, err)
	}
	return infraMigrationReport{
		Outcome: infraMigrationStranded, Stranded: gap.Stranded, HeldDifferent: gap.HeldDifferent, PresumedReused: gap.PresumedReused, Declassifiable: gap.Declassifiable,
		Retained: gap.Retained, Unrecorded: gap.Unrecorded, ClearUnfinished: notePresent && !note.Complete, LostCrossEdges: note.LostCrossEdges,
	}
}

// reportUncheckableConvergence reports a converged city whose convergence could
// not be re-proved, and says which of the two things the operator is looking
// at: the city is fine as far as anything here knows, and the CHECK is what
// failed.
//
// The marker is what makes that assertable. It is durable evidence that the
// copy completed and the equality stage passed, and a store that would not
// open a minute ago does not retract it. So the message names the fault rather
// than claiming the copy never happened — and the boot still refuses, because
// a check that could not run is not permission to serve.
func reportUncheckableConvergence(target infraBindingTarget, logPrefix string, stderr io.Writer, cause error) infraMigrationReport {
	fmt.Fprintf(stderr, "%s: %s converged (%s records it) and this could NOT be re-checked for stranded writes: %v. That is a failure of the check, not evidence the copy never happened. Resolve the fault and start again.\n", //nolint:errcheck // best-effort stderr
		logPrefix, target.Database, target.MarkerPath(), cause)
	return infraMigrationReport{
		Outcome: infraMigrationUncheckable,
		Fault: fmt.Errorf("%s converged (%s records it) and the stranded-write re-check could not run: %w",
			target.Database, target.MarkerPath(), cause),
		Transient:          isTransientStoreFault(cause),
		FaultFromWorkStore: faultFromWorkStore(cause),
	}
}

// infraWorkStoreFault wraps an error that happened reading the WORK STORE —
// never the binding, a local manifest or a cleared note — so that origin
// survives unwrapping all the way to confirmInfraContainment's report and
// from there to a containment lease's RecheckFailureFromWorkStore (design
// doc carry-over 3). It changes nothing about how the error is classified or
// displayed: isTransientStoreFault still reads straight through it via
// Unwrap, and its Error() is the wrapped error's own text verbatim.
type infraWorkStoreFault struct{ err error }

func (f infraWorkStoreFault) Error() string { return f.err.Error() }
func (f infraWorkStoreFault) Unwrap() error { return f.err }

// faultFromWorkStore reports whether err, or anything it wraps, is an
// infraWorkStoreFault: the read that failed was of the work store itself.
func faultFromWorkStore(err error) bool {
	var f infraWorkStoreFault
	return errors.As(err, &f)
}

// infraContainmentGap is what one containment re-check found: the source infra
// beads the binding cannot read, split by whether the copy is known to have
// delivered them.
type infraContainmentGap struct {
	// Stranded holds the sorted ids of source beads the proven copy never
	// carried: they are absent from the binding AND absent from the manifest of
	// what the equality stage proved. The binding never received them, so no
	// lifecycle of its own could have removed them. These are the defect.
	Stranded []string
	// RemovedSinceCutover counts source beads the manifest records as delivered
	// that the binding no longer holds. The copy demonstrably put them there, so
	// their absence is a binding-side removal — overwhelmingly wisp GC and mail
	// retention, which hard-delete rows the retained source keeps forever. A
	// removal from any other cause leaves identical evidence and is therefore
	// inside this count rather than distinguished from it.
	RemovedSinceCutover int
	// Retained holds the sorted ids of the work store's infrastructure rows
	// that are NOT stranded: the copies the cutover retained (whether the
	// binding still holds its own copy or its GC collected it), any row a
	// recovery proved into the binding, and a row whose id the binding holds
	// for that very bead though the manifest does not record it. Every one is
	// a second row under an id the binding owns, and the clear removes them,
	// the Unrecorded ones once recover-stranded has recorded them.
	Retained []string
	// Unrecorded holds the sorted ids, among Retained, that the manifest does
	// not record as the bead the copy carried: a row whose id the binding
	// holds for that very bead (the residue of an interrupted recover-stranded,
	// or a row an older build's recover-stranded carried), and a row the
	// manifest lists with no time that judges it (infraManifestLegacyUnbounded)
	// that the binding no longer holds. The clear removes only what the
	// manifest records and refuses these, so recover-stranded comes first: it
	// records them once it proves them, and the clear then removes them.
	Unrecorded []string
	// HeldDifferent holds the sorted ids, among Stranded, under which the
	// binding holds another bead (infraHeldRowIsThisBead): typically the bead
	// the copy carried, after the work store minted its id again. No copy can
	// carry such a row under its id; only recover-stranded's per-id choices
	// resolve it (infra_class_recover_held.go).
	HeldDifferent []string
	// PresumedReused holds the sorted ids, among Stranded, that a legacy
	// manifest lists by a bare id they are younger than
	// (infraManifestPresumedReused) and the binding does not hold. No unfenced
	// writer need have written them: an older build's recover-stranded may
	// have carried them, and the binding since collected the bead. Only the
	// operator's --move or --record-carried resolves an open one.
	PresumedReused []string
	// Declassifiable maps the ids among Stranded that the binding does not
	// hold and no legacy manifest presumes reused, and that metadata ALONE
	// made infrastructure class (coordclass.ClassMetadataOnly), to the keys
	// whose removal returns them to work. The usual one is ordinary work an
	// agent's plain `bd create` stamped with its workflow root as provenance
	// (substrate 2026-11-09): repaired in place by unsetting the key, not by a
	// copy that hands the work to the workflow's ownership.
	Declassifiable map[string][]string
}

// infraStrandedAdvice is the remedy every surface that names stranded rows
// carries, split by why each is stranded, so no subset is told something false
// about it: the ids the binding holds for a different bead lead (their remedy
// is a per-id choice, not a copy), then the presumed-reused ids (a per-id
// --move or --record-carried, not an unfenced writer), and only the rest —
// absent from the binding, written by a writer the migration could not fence —
// are told to copy them in.
func infraStrandedAdvice(stranded, heldDifferent, presumed []string) string {
	return infraStrandedAdviceFor(stranded, heldDifferent, presumed, nil)
}

// infraStrandedAdviceFor is infraStrandedAdvice with the declassifiable rows
// (infraContainmentGap.Declassifiable) told their in-place repair first: such
// a row is usually ordinary work that names its workflow, and copying it into
// the binding hands it to that workflow (its cleanup closes it, it takes no
// comments, and work readers stop seeing it).
func infraStrandedAdviceFor(stranded, heldDifferent, presumed []string, declassifiable map[string][]string) string {
	var parts []string
	if advice := infraHeldDifferentAdvice(heldDifferent); advice != "" {
		parts = append(parts, advice)
	}
	if len(presumed) > 0 {
		parts = append(parts, fmt.Sprintf("%d of them (%s) are listed by a bare id in a manifest an earlier build wrote, and are younger than it: an older recover-stranded may have carried each and the binding since collected it, or the id was minted again. A closed one is moved by `%s`; decide each open one with --%s <id> (copy it into the binding) or --%s <id> (record it as carried, so the clear deletes its work-store row; the backup keeps it).",
			len(presumed), infraStrandedIDList(presumed), storageRecoveryInstruction(), strandedMoveFlag, strandedRecordCarriedFlag))
	}
	skip := setOf(append(append([]string(nil), heldDifferent...), presumed...))
	var declass []string
	for _, id := range stranded {
		if _, ok := declassifiable[id]; ok && !skip[id] {
			declass = append(declass, id)
			skip[id] = true
		}
	}
	if len(declass) > 0 {
		parts = append(parts, infraDeclassifyAdvice(declass, declassifiable))
	}
	var absent []string
	for _, id := range stranded {
		if !skip[id] {
			absent = append(absent, id)
		}
	}
	if len(absent) > 0 {
		lead := fmt.Sprintf("%d of them (%s) are", len(absent), infraStrandedIDList(absent))
		if len(absent) == len(stranded) {
			lead = "They are"
		}
		parts = append(parts, fmt.Sprintf("%s absent from the binding: a writer this migration could not fence wrote them to the source during or after the cutover. Stop every writer and copy them into the binding with:  %s.", lead, storageRecoveryInstruction()))
	}
	return strings.Join(parts, " ")
}

// infraDeclassifyAdvice tells the declassifiable stranded rows their two
// remedies, the in-place repair first and spelled per id.
func infraDeclassifyAdvice(ids []string, declassifiable map[string][]string) string {
	lead := fmt.Sprintf("%d of them (%s) are", len(ids), infraStrandedIDList(ids))
	if len(ids) == 1 {
		lead = fmt.Sprintf("%s is", ids[0])
	}
	keySet := map[string]bool{}
	commands := make([]string, 0, min(len(ids), infraStrandedIDsReported))
	for i, id := range ids {
		for _, k := range declassifiable[id] {
			keySet[k] = true
		}
		if i < infraStrandedIDsReported {
			commands = append(commands, "`"+coordclass.DeclassifyCommand(id, declassifiable[id])+"`")
		}
	}
	more := ""
	if len(ids) > len(commands) {
		more = fmt.Sprintf(" (and the same for the %d more)", len(ids)-len(commands))
	}
	keys := sortedSetKeys(keySet)
	return fmt.Sprintf("%s infrastructure class only because of metadata (%s). If one is ordinary work that names its workflow as a reference, remove the key on the running city, no stop needed: %s%s; gc judges that write and allows it, and the next `gc storage status` no longer counts it. If one really is a workflow step a writer gc could not fence created, copy it into the binding instead with:  %s --%s <id>.",
		lead, strings.Join(keys, ", "), strings.Join(commands, ", "), more, storageRecoveryInstruction(), strandedMoveFlag)
}

func sortedSetKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// classifyInfraContainmentGap classifies every source infrastructure bead the binding
// cannot read against the manifest of what the copy was proven to deliver. It
// opens the binding read-only and the work store through the city's normal
// work-store opener, and creates nothing: a converged city must not be mutated
// by its own convergence check.
func classifyInfraContainmentGap(cityPath string, target infraBindingTarget, manifest infraCopyManifest) (infraContainmentGap, error) {
	return classifyInfraContainmentGapLeaving(cityPath, target, manifest, nil)
}

// classifyInfraContainmentGapLeaving is classifyInfraContainmentGap without
// the work-store rows leave reports, which it neither classifies nor judges
// by the binding's row under their id: a reverse leaves out the rows it
// wrote itself, which would otherwise cost one binding read each.
func classifyInfraContainmentGapLeaving(cityPath string, target infraBindingTarget, manifest infraCopyManifest, leave func(beads.Bead) bool) (infraContainmentGap, error) {
	source, err := openInfraMigrationSource(cityPath)
	if err != nil {
		return infraContainmentGap{}, infraWorkStoreFault{fmt.Errorf("opening work store: %w", err)}
	}
	defer closeBeadStoreHandle(source) //nolint:errcheck // best-effort close

	rows, err := readInfraSnapshotAt(source, manifest.Generation)
	if err != nil {
		return infraContainmentGap{}, infraWorkStoreFault{fmt.Errorf("reading work store: %w", err)}
	}
	if leave != nil {
		rows = slices.DeleteFunc(rows, leave)
	}

	// Opened even when the work store holds nothing to classify — the normal
	// state of a cleared city — so a converged verdict always rests on a
	// binding this check actually read.
	destination, err := openInfraBindingReadOnly(target)
	if err != nil {
		return infraContainmentGap{}, fmt.Errorf("opening binding %q at %s: %w", target.Binding, target.Database, err)
	}
	defer closeBeadStoreHandle(destination) //nolint:errcheck // best-effort close
	if len(rows) == 0 {
		return infraContainmentGap{}, nil
	}

	have, err := infraBindingResidentIDs(destination)
	if err != nil {
		return infraContainmentGap{}, err
	}
	// A row the binding holds that the manifest does not record as carried is
	// judged by the binding's row under its id, the question recover-stranded
	// asks of the same row, so the two never disagree about a held id. One
	// read per such row, and a city that serves has none.
	gap := infraContainmentGap{}
	for _, b := range rows {
		if !gap.classify(b, have[b.ID], manifest) {
			continue
		}
		occupant, held, err := readInfraHeldRow(destination, b.ID)
		if err != nil {
			return infraContainmentGap{}, err
		}
		if !held {
			// The binding's own GC collected it after the id list was read.
			gap.classify(b, false, manifest)
			continue
		}
		gap.judgeByOccupant(b, occupant)
	}
	sort.Strings(gap.Stranded)
	sort.Strings(gap.Retained)
	sort.Strings(gap.Unrecorded)
	sort.Strings(gap.HeldDifferent)
	sort.Strings(gap.PresumedReused)
	return gap, nil
}

// classify files one work-store infrastructure row by the manifest, or
// reports that the binding's row under its id must decide (judgeByOccupant).
// held is whether the binding holds a row under its id.
//
// The manifest is consulted by (id, created_at), never by id alone, and that
// order of questions is the fix for reused ids (infra_copy_manifest.go):
//
//   - the bead the copy carried is retained, and counted as removed since
//     cutover when the binding no longer holds it;
//   - any other row the binding holds, whatever its age, is the binding's
//     row's to decide: the manifest does not say which bead that row is;
//   - a row the manifest lists with no time that judges it (an unbounded
//     legacy entry, or a row with no created_at), which the binding no
//     longer holds, keeps the id-only reading it always had (retained,
//     removed since cutover), and is unrecorded: nothing ties it to the bead
//     the entry names, so the clear refuses it;
//   - any other row the binding does not hold was never carried as far as
//     the manifest shows: its id is unlisted, listed for a DIFFERENT bead
//     because bd minted the id again after the copy, or listed by a bare id
//     the row is younger than (presumed reused, which recover-stranded does
//     not move back open without a per-id answer). It is stranded.
func (gap *infraContainmentGap) classify(b beads.Bead, held bool, manifest infraCopyManifest) (byOccupant bool) {
	match := manifest.Match(b)
	switch {
	case match == infraManifestCarried:
		if !held {
			gap.RemovedSinceCutover++
		}
		gap.Retained = append(gap.Retained, b.ID)
	case held:
		return true
	case match == infraManifestLegacyUnbounded:
		gap.RemovedSinceCutover++
		gap.Retained = append(gap.Retained, b.ID)
		gap.Unrecorded = append(gap.Unrecorded, b.ID)
	default:
		gap.Stranded = append(gap.Stranded, b.ID)
		if match == infraManifestPresumedReused {
			gap.PresumedReused = append(gap.PresumedReused, b.ID)
		} else if keys, ok := coordclass.ClassMetadataOnly(b); ok {
			if gap.Declassifiable == nil {
				gap.Declassifiable = make(map[string][]string)
			}
			gap.Declassifiable[b.ID] = keys
		}
	}
	return false
}

// judgeByOccupant files a row the binding holds that the manifest does not
// record as carried, by occupant, the binding's row under its id:
//
//   - occupant is this very bead (infraHeldRowIsThisBead), which an earlier
//     recover-stranded carried, or an interrupted one left behind, and the
//     binding has served since. The binding can read it, so it is no strand
//     but a second copy of a bead the binding owns: retained, and unrecorded,
//     so recover-stranded records it before the clear removes it.
//   - occupant is another bead: stranded, and named apart, because the
//     refusal must not tell the operator the id is absent from the binding,
//     nor that a copy will clear it.
func (gap *infraContainmentGap) judgeByOccupant(b, occupant beads.Bead) {
	if infraHeldRowIsThisBead(b, occupant) {
		gap.Retained = append(gap.Retained, b.ID)
		gap.Unrecorded = append(gap.Unrecorded, b.ID)
		return
	}
	gap.Stranded = append(gap.Stranded, b.ID)
	gap.HeldDifferent = append(gap.HeldDifferent, b.ID)
}

// infraBindingResidentIDs is the binding's whole id set, both tiers and closed
// rows included: the "have" side of the containment check. It asks for the ids
// alone through beads.ResidentIDs, which answers for a bare sqlite engine only,
// because the check needs nothing else and the binding is the city's largest
// store — on the measured city a hydrated list was ~15 s of every relocated CLI
// command's boot gate. Any other store, a wrapped one included, is listed in
// full.
func infraBindingResidentIDs(destination beads.Store) (map[string]bool, error) {
	if ids, ok, err := beads.ResidentIDs(destination); ok || err != nil {
		if err != nil {
			return nil, fmt.Errorf("listing binding: %w", err)
		}
		have := make(map[string]bool, len(ids))
		for _, id := range ids {
			have[id] = true
		}
		return have, nil
	}
	copied, err := destination.List(beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		return nil, fmt.Errorf("listing binding: %w", err)
	}
	have := make(map[string]bool, len(copied))
	for _, b := range copied {
		have[b.ID] = true
	}
	return have, nil
}

// infraPathExists reports whether path exists, distinguishing absence from an
// unreadable parent so a permission fault is never read as "not migrated".
func infraPathExists(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// readInfraSnapshot returns every infra-class bead in the work store, both
// tiers and including closed rows. Closed rows cross deliberately: an order's
// finalize votes, a delivered message, and a completed session lifecycle bead
// are all terminal yet still read after the cutover, and the destination's
// retention sweeper is off by default so history survives the rollback window.
func readInfraSnapshot(source beads.Store) ([]beads.Bead, error) {
	return readInfraSnapshotAt(source, coordclass.CurrentGeneration)
}

// readInfraSnapshotAt is readInfraSnapshot under classifier generation gen.
// Every verdict judged against a copy manifest selects its rows with the
// manifest's generation: a row the copy's own classifier left as work was
// never in its scope, and a later classifier must not turn it into a strand,
// a retained copy, or a row to move (infra_copy_manifest.go, "The classifier
// generation").
func readInfraSnapshotAt(source beads.Store, gen coordclass.Generation) ([]beads.Bead, error) {
	infra, _, err := readInfraSnapshotWithIDs(source, gen)
	return infra, err
}

// readInfraSnapshotWithIDs is readInfraSnapshotAt, also returning the id of
// every row the work store holds, infrastructure or not, from the same list.
func readInfraSnapshotWithIDs(source beads.Store, gen coordclass.Generation) ([]beads.Bead, map[string]bool, error) {
	infra, all, err := readInfraSnapshotRows(source, gen)
	if err != nil {
		return nil, nil, err
	}
	return infra, infraRowIDs(all), nil
}

// infraRowIDs is the id set of rows.
func infraRowIDs(rows map[string]beads.Bead) map[string]bool {
	ids := make(map[string]bool, len(rows))
	for id := range rows {
		ids[id] = true
	}
	return ids
}

// readInfraSnapshotRows is readInfraSnapshotAt, also returning every row the
// work store holds, infrastructure or not, by id, from the same list: the
// cross-boundary plan judges the work rows an edge joins by their status.
//
// The list is a full scan, and asked for as one (beads.ListFullScan): on a
// remote work store it runs to beads.RemoteLedgerScanDeadline rather than the
// read budget, so a census of a slow store finishes instead of failing at
// 90s with nothing wrong (the read budget still bounds its retries).
func readInfraSnapshotRows(source infraRowLister, gen coordclass.Generation) ([]beads.Bead, map[string]beads.Bead, error) {
	rows, err := beads.ListFullScan(source, beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		return nil, nil, fmt.Errorf("listing work store: %w", err)
	}
	all := make(map[string]beads.Bead, len(rows))
	infra := make([]beads.Bead, 0, len(rows))
	moves := infraClassMoves(gen)
	for _, b := range rows {
		all[b.ID] = b
		if moves(b) {
			infra = append(infra, b)
		}
	}
	return infra, all, nil
}

// infraSourceEdgePayloadRefusal reads the source's edges and their payloads in
// one pass and returns them as the copy's plan (whether any within-infra edge
// CARRIES a payload included), or the refusal for a source whose payloads this
// copy or the clear after it cannot READ. allIDs is every row the work store
// holds, which lets a store that lists edges in batches answer the dependents
// of the slice from its rows' down edges; nil reads each infra row both ways.
//
// It answers both from one walk because the caller needs both and the read is
// the expensive part: whether any payload exists at all is what decides whether
// the destination has to be able to carry one, and taking that answer from a
// second pass would double an O(dependents) read per edge on Dolt for a fact
// the first pass already saw.
//
// It used to refuse a source that carried a payload at all, because the copy
// had no way to carry one: it re-added edges through beads.Dep, which holds the
// pair and the type and nothing else. That is no longer true —
// beads.DepMetadataWriter is the carry, and infraCopyDepEdge uses it — so what
// remains here is the half that was always the point. A payload the copy cannot
// read is a payload it would drop, and on the destination a dropped payload is
// worse than absent: setGraphEdgeMetadataTx clears the pair's sidecar before
// deciding it has nothing to store.
//
// So a source this build cannot ask is still refused. "No reader" and "no
// payloads" are different answers, and treating the first as the second is
// precisely the conflation that let the drop go unnoticed. Every store on the
// deployed migration path answers: the SQLite and native-Dolt leaves read their
// own column, MemStore reports honestly that it has no way to hold a payload
// and the file store answers through the MemStore it embeds (asserted in
// internal/beads/filestore.go so a refactor cannot quietly mute it), and the
// caching, policy, and strict wrappers forward. What
// remains mute is beads.BdStore and the exec store, whose payloads live behind a
// bd process that offers no dependency-metadata read today (bd dep add takes no
// metadata flag; a payload reaches bd only through a create --graph plan, and bd
// dep list --json does not report it). A city on either of those is refused by
// name until that read exists — tracked as ga-qcpgy.
//
// The per-edge read stays even though importInfraSnapshot reads every edge
// again a moment later. It is what `gc storage preflight` runs to answer "would
// a read fail inside my window", and the preflight opens no destination, so a
// refusal that lived only in the import would be one the rehearsal could not
// reach.
//
// carrying looks only at edges whose BOTH endpoints are infra, matching what
// the copy re-adds: a cross-boundary edge into work is not carried, so its
// payload never asks anything of the destination. The read, though, covers
// every edge the clear backs up with its payload after the marker
// (infraBackupEntryFor): each infra row's edges down, and its edges up from a
// row outside the slice. A source that cannot answer one of those would pass
// here and fail in the clear, past the point the cutover can be abandoned, so
// it is refused now, before anything is written.
//
// A source whose protocol carries no payload at all (a generic exec store,
// beads.DepMetadataAbsentByProtocol) is the one source that cannot be asked
// and is not refused: nothing can have stored a payload through it. blind names
// that protocol, for the manifest and the operator.
func infraSourceEdgePayloadRefusal(source beads.Store, rows []beads.Bead, allIDs map[string]bool) (infraCopyPlan, error) {
	plan := infraCopyPlan{rows: rows, infraIDs: make(map[string]bool, len(rows)), up: map[string][]beads.Dep{}}
	for _, b := range rows {
		plan.infraIDs[b.ID] = true
	}
	// Whether the payloads can be read at all is asked first: a source that
	// cannot answer is refused before the walk over every edge it holds.
	protocol, blind := beads.DepMetadataAbsent(source)
	reader, ok := source.(beads.DepMetadataReader)
	if !blind && !ok {
		return plan, fmt.Errorf("work store %T cannot report whether its dependency edges carry payloads, and an unanswerable source is not an empty one: refusing to copy edges whose payloads would be dropped without a trace (%w)", source, beads.ErrDepMetadataUnsupported)
	}
	// The edges, in one batched pass over every row the work store holds
	// when it can list them in batches (the dependents of an infra row are
	// the down edges of whatever row holds them), otherwise both directions
	// of each infra row.
	batch, _ := beads.As[beads.DependencyBatchLister](source)
	if batch != nil && allIDs != nil {
		all, err := readInfraDownEdges(batch, source, sortedMapKeys(allIDs))
		if err != nil {
			return plan, fmt.Errorf("listing deps to check for edge payloads: %w", err)
		}
		plan.down = make(map[string][]beads.Dep, len(rows))
		for id, deps := range all {
			if plan.infraIDs[id] {
				plan.down[id] = deps
				continue
			}
			for _, d := range deps {
				if plan.infraIDs[d.DependsOnID] {
					plan.up[d.DependsOnID] = append(plan.up[d.DependsOnID], d)
				}
			}
		}
	} else {
		var err error
		if plan.down, err = readInfraDownEdges(nil, source, sortedMapKeys(plan.infraIDs)); err != nil {
			return plan, fmt.Errorf("listing deps to check for edge payloads: %w", err)
		}
		for _, b := range rows {
			up, err := source.DepList(b.ID, "up")
			if err != nil {
				return plan, fmt.Errorf("listing dependents of %s to check for edge payloads: %w", b.ID, err)
			}
			for _, d := range up {
				if !plan.infraIDs[d.IssueID] {
					plan.up[b.ID] = append(plan.up[b.ID], beads.Dep{IssueID: d.IssueID, DependsOnID: b.ID, Type: d.Type})
				}
			}
		}
	}
	if blind {
		plan.blind, plan.payloads = protocol, map[beads.DepPair]string{}
		return plan, nil
	}
	// Every edge the copy or the clear reads a payload of: each infra row's
	// edges down, and its edges up from a row outside the slice.
	read := make(map[string][]beads.Dep, len(plan.down))
	for id, deps := range plan.down {
		read[id] = deps
	}
	for _, deps := range plan.up {
		for _, d := range deps {
			read[d.IssueID] = append(read[d.IssueID], d)
		}
	}
	batchReader, _ := beads.As[beads.DepMetadataBatchReader](source)
	got, err := readInfraPayloads(batchReader, reader, read, func(beads.Dep) bool { return true })
	if err != nil {
		return plan, err
	}
	plan.payloads = make(map[beads.DepPair]string, len(got))
	for _, deps := range read {
		for _, d := range deps {
			pair := beads.DepPair{IssueID: d.IssueID, DependsOnID: d.DependsOnID}
			payload, carried := got[pair]
			if !carried {
				continue
			}
			plan.payloads[pair] = payload
			if plan.infraIDs[d.IssueID] && plan.infraIDs[d.DependsOnID] {
				plan.carrying = true
			}
		}
	}
	return plan, nil
}

// infraBoundaryRefusal is the city copy's refusal of edges it cannot move
// across the boundary (D9), by bead, each with its fix. Nothing was written.
type infraBoundaryRefusal struct {
	Refusals []rigImportRefusal
}

func (e *infraBoundaryRefusal) Error() string {
	lines := make([]string, 0, len(e.Refusals))
	for _, r := range e.Refusals {
		lines = append(lines, "  - "+r.String())
	}
	return fmt.Sprintf("%d edge shape(s) cannot cross from the work store into the binding, and no cross-store edge is ever written; nothing was copied:\n%s", len(e.Refusals), strings.Join(lines, "\n"))
}

// infraCityBoundaryProbe reads, from the stores other than the work store
// and the binding, the blockers an open moved row waits on that the source
// does not hold (probeElsewhere): every bound rig whose store is not the
// city's, and the city work store too when the copy reads the backup. cfg
// names the rigs; nil reads the open window's, else the city's on disk.
// Overridden by tests.
var infraCityBoundaryProbe = func(cityPath string, cfg *config.City, ids []string, fromBackup bool) (map[string][]beads.Bead, []string) {
	var unread []string
	if cfg == nil {
		cfg, _ = migrationWindowOpen(cityPath)
	}
	if cfg == nil {
		loaded, err := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
		if err != nil {
			unread = append(unread, fmt.Sprintf("the rig stores (the city config does not load: %v)", err))
		}
		cfg = loaded
	}
	env := rigImportEnv{CityPath: cityPath, Cfg: cfg}
	found, more := probeElsewhere(env, "", resolveStoreScopeRoot(cityPath, cityPath), fromBackup, ids)
	return found, append(unread, more...)
}

// planInfraCityBoundary plans the city copy's boundary edges with the shared
// crossBoundaryPlan (D9) over the snapshot the copy read: every
// infrastructure row moves, and all is every row the source holds by id (the
// work store's rows; only the infrastructure rows when the source is the
// backup). A refused shape is returned as *infraBoundaryRefusal.
func planInfraCityBoundary(cityPath string, cfg *config.City, plan *infraCopyPlan, all map[string]beads.Bead, fromBackup bool) error {
	snap := rigSnapshot{byID: all, down: make(map[string][]beads.Dep, len(plan.down)+len(plan.up))}
	for id, deps := range plan.down {
		snap.down[id] = deps
	}
	for _, deps := range plan.up {
		for _, d := range deps {
			snap.down[d.IssueID] = append(snap.down[d.IssueID], d)
		}
	}
	snap.rows = make([]beads.Bead, 0, len(all))
	for _, id := range sortedMapKeys(all) {
		snap.rows = append(snap.rows, all[id])
	}
	in := crossBoundaryInput{
		Snap:       snap,
		Moves:      infraClassMoves(coordclass.CurrentGeneration),
		Moved:      plan.infraIDs,
		WorkNoun:   "work",
		SourceNoun: "the work store",
	}
	if ids := infraCityElsewhereCandidates(*plan, all); len(ids) > 0 {
		in.Elsewhere, in.ElsewhereUnread = infraCityBoundaryProbe(cityPath, cfg, ids, fromBackup)
	}
	plan.boundary = crossBoundaryPlan(in)
	if len(plan.boundary.Refusals) > 0 {
		return &infraBoundaryRefusal{Refusals: plan.boundary.Refusals}
	}
	plan.copied = make(map[beads.DepPair]bool, len(plan.boundary.Copy))
	for _, d := range plan.boundary.Copy {
		pair := beads.DepPair{IssueID: d.IssueID, DependsOnID: d.DependsOnID}
		plan.copied[pair] = true
		if _, carried := plan.payloads[pair]; carried {
			plan.carrying = true
		}
	}
	return nil
}

// infraMintedGate is one cross-store gate the copy minted, as the equality
// stage found it in the binding.
type infraMintedGate struct {
	ID, Owner, Blocker string
}

// infraCopyHoldsRefusal plans the city copy's boundary edges
// (planInfraCityBoundary) and refuses with every edge hold the plan cannot
// carry, in one refusal. The holds bd keeps in a carried bead's status cross
// as parked holds (infraCarryParkedHold). The migration and preflight both
// run it.
func infraCopyHoldsRefusal(cityPath string, cfg *config.City, plan *infraCopyPlan, all map[string]beads.Bead, fromBackup bool) error {
	return planInfraCityBoundary(cityPath, cfg, plan, all, fromBackup)
}

// infraUnheldExternalBlockers names each open moved row that waits, through
// a blocking edge, on an "external:<id>" reference whose bead no store holds:
// not the work store, nor a bound rig. The copy carries such an edge as it is,
// and on a split city the readers enforce it (beads.ExternalBlockerTarget): a
// blocker no store holds keeps its dependent waiting, so the row arrives
// blocked until something holds and closes that bead. A capability reference
// ("external:<rig>:<capability>") names no bead and never blocks. unread
// names the stores that could not be read.
func infraUnheldExternalBlockers(cityPath string, cfg *config.City, plan infraCopyPlan, all map[string]beads.Bead) (lines, unread []string) {
	byTarget := map[string][]string{}
	for _, b := range plan.rows {
		if !rigRowOpen(b) {
			continue
		}
		for _, d := range plan.down[b.ID] {
			if !beads.IsReadyBlockingDependencyType(d.Type) || !strings.HasPrefix(d.DependsOnID, "external:") {
				continue
			}
			target, capability := beads.ExternalBlockerTarget(d.DependsOnID)
			if capability || target == "" {
				continue
			}
			if _, held := all[target]; held {
				continue
			}
			byTarget[target] = append(byTarget[target], fmt.Sprintf("%s -[%s]-> %s", b.ID, d.Type, d.DependsOnID))
		}
	}
	if len(byTarget) == 0 {
		return nil, nil
	}
	found, unread := infraCityBoundaryProbe(cityPath, cfg, sortedMapKeys(byTarget), false)
	for _, target := range sortedMapKeys(byTarget) {
		if len(found[target]) == 0 {
			lines = append(lines, byTarget[target]...)
		}
	}
	return lines, unread
}

// infraCityElsewhereCandidates names the blockers the city plan looks for
// outside the source and the binding: targets of an open moved row's
// blocking or membership edge that the source does not hold. A blocking
// edge's ':'-holding target that bd files as external to its row
// (beads.BlockingTargetIsExternalLiteral) is not looked for, as in the rig
// import's elsewhereCandidates.
func infraCityElsewhereCandidates(plan infraCopyPlan, all map[string]beads.Bead) []string {
	want := map[string]bool{}
	for _, b := range plan.rows {
		if !rigRowOpen(b) {
			continue
		}
		for _, d := range plan.down[b.ID] {
			blocking := beads.IsReadyBlockingDependencyType(d.Type)
			if !blocking && !rigMembershipEdge(d.Type) {
				continue
			}
			if blocking && beads.BlockingTargetIsExternalLiteral(b.ID, d.DependsOnID) {
				continue
			}
			if _, ok := all[d.DependsOnID]; ok || strings.HasPrefix(d.DependsOnID, "external:") {
				continue
			}
			want[d.DependsOnID] = true
		}
	}
	return sortedMapKeys(want)
}

// infraDestinationEdgePayloadRefusal returns the refusal for a destination that
// cannot carry a payload the source holds, or nil when there is nothing to
// carry or the destination can carry it.
//
// infraCopyDepEdge reaches the same conclusion for the same city, one edge at a
// time — but it runs inside importInfraSnapshot, which is after
// prepareInfraDestination has DELETED the rows an interrupted earlier attempt
// stamped. This segment's rule is that a city the copy will not finish is
// refused before the destination is touched, so the writer is asserted once
// here, next to the source refusal. infraCopyDepEdge keeps its per-edge check
// as the backstop for the recovery path, which restores single edges and has no
// snapshot to walk.
//
// The narrowness is the same as infraCopyDepEdge's and matters as much: a store
// with no writer is a perfectly good destination for a city whose edges hold
// nothing, and refusing it unconditionally would reject every destination in
// this tree apart from SQLite.
func infraDestinationEdgePayloadRefusal(destination beads.Store, carrying bool) error {
	if !carrying {
		return nil
	}
	if _, ok := destination.(beads.DepMetadataWriter); !ok {
		return fmt.Errorf("the work store carries at least one within-infra dependency edge payload and binding store %T cannot carry one: refusing before the destination is touched rather than stopping mid-copy with rows already cleared", destination)
	}
	return nil
}

// infraEdgePayload is one edge's payload as a store reports it: the bytes, and
// whether a payload is carried at all.
//
// The two are kept together rather than collapsed to a string because absent
// and present-but-empty must stay distinguishable — the rule the binding's own
// adoption witness states (internal/storebinding/sqlite/graph_witness.go) and
// the one a copy is most likely to blur, since both engines spell "carries
// nothing" as the empty string.
type infraEdgePayload struct {
	Payload string
	Carried bool
}

// infraReadEdgePayload reads one edge's payload through a store, normalizing an
// engine's rendering of "no payload" to no payload.
//
// The normalization is what makes the source's answer and the destination's
// answer comparable at all. Dolt types the column as JSON and hands back "{}"
// for an edge added without metadata; SQLite stores nothing and hands back "".
// NativeDoltStore.DepMetadata already filters through beads.DepMetadataCarries,
// so this is belt-and-braces for that leaf — but it is load-bearing for any
// other reader, and it is what lets infraCopyDepEdge write nothing rather than
// writing "{}" into the destination's sidecar, where it would read back as a
// payload the source never had.
//
// A store whose protocol carries no payload (beads.DepMetadataAbsentByProtocol)
// answers "carries none" for every edge: that is what its declaration says.
func infraReadEdgePayload(store beads.Store, issueID, dependsOnID string) (infraEdgePayload, error) {
	if _, absent := beads.DepMetadataAbsent(store); absent {
		return infraEdgePayload{}, nil
	}
	reader, ok := store.(beads.DepMetadataReader)
	if !ok {
		return infraEdgePayload{}, infraEdgePayloadUnanswerable(fmt.Sprintf("%T", store), issueID, dependsOnID)
	}
	return infraReadEdgePayloadFrom(reader, issueID, dependsOnID)
}

// infraEdgePayloadUnanswerable is infraReadEdgePayload's refusal of a store,
// of type engine, that has no payload read.
func infraEdgePayloadUnanswerable(engine, issueID, dependsOnID string) error {
	return fmt.Errorf("store %s cannot report the payload on dep %s -> %s, and an unanswerable store is not an empty one", engine, issueID, dependsOnID)
}

// infraReadEdgePayloadFrom is infraReadEdgePayload on a store's payload read.
func infraReadEdgePayloadFrom(reader beads.DepMetadataReader, issueID, dependsOnID string) (infraEdgePayload, error) {
	payload, carried, err := reader.DepMetadata(issueID, dependsOnID)
	if err != nil {
		return infraEdgePayload{}, fmt.Errorf("reading the payload on dep %s -> %s: %w", issueID, dependsOnID, err)
	}
	if !carried || !beads.DepMetadataCarries(payload) {
		return infraEdgePayload{}, nil
	}
	return infraEdgePayload{Payload: payload, Carried: true}, nil
}

// infraCopyDepEdge re-adds one edge on the destination, carrying whatever
// payload the source holds for it.
//
// It is the one place either copy path writes an edge — the migration's import
// and the stranded-row recovery both go through it — because the payload is
// easy to forget and a forgotten payload is silent. A destination that cannot
// carry one is refused rather than written to, but only when there is a payload
// to carry: a store with no writer is a perfectly good destination for a city
// whose edges hold nothing, and refusing it unconditionally would reject every
// destination this tree has apart from SQLite.
func infraCopyDepEdge(destination, source beads.Store, issueID, dependsOnID, depType string) error {
	edge, err := infraReadEdgePayload(source, issueID, dependsOnID)
	if err != nil {
		return err
	}
	if !edge.Carried {
		return destination.DepAdd(issueID, dependsOnID, depType)
	}
	writer, ok := destination.(beads.DepMetadataWriter)
	if !ok {
		return fmt.Errorf("dep %s -> %s carries an edge payload and binding store %T cannot carry one: refusing rather than adding the edge without it, which would drop the payload silently", issueID, dependsOnID, destination)
	}
	return writer.DepAddWithMetadata(issueID, dependsOnID, depType, edge.Payload)
}

// prepareInfraDestination makes the destination safe to import into.
//
// An empty destination is ready as-is. A destination holding only rows this
// migration stamped is an interrupted earlier attempt: those rows are dropped
// so the import cannot resurrect state the still-authoritative source has since
// changed. Any unstamped row is content this migration did not put there — a
// genesis city, or a store already in service — and the migration refuses
// rather than overwriting it.
func prepareInfraDestination(destination beads.Store, plan *infraCopyPlan) (infraPrepared, error) {
	prepared := infraPrepared{kept: map[string]bool{}, edges: map[beads.DepPair]beads.DepWithPayload{}, gates: map[beads.DepPair]string{}}
	existing, err := destination.List(beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		return prepared, fmt.Errorf("listing binding: %w", err)
	}
	if err := infraDestinationPopulatedRefusal(existing); err != nil {
		return prepared, err
	}
	prepared.stamped = len(existing)
	// Resumable copy: a stamped row that still equals the source stays, and
	// so does an edge between two kept rows that already carries the planned
	// type and payload. The proof is the verify that follows, against a
	// re-read source, so keeping them weakens nothing; a row the source
	// changed since is deleted (with its edges) and copied again.
	var drop []string
	if plan != nil && len(existing) > 0 {
		want := make(map[string]beads.Bead, len(plan.rows))
		for _, b := range plan.rows {
			want[b.ID] = b
		}
		ids := make([]string, 0, len(existing))
		for _, b := range existing {
			ids = append(ids, b.ID)
		}
		batch, _ := beads.As[beads.DependencyBatchLister](destination)
		gotDeps, err := readInfraDownEdges(batch, destination, ids)
		if err != nil {
			return prepared, fmt.Errorf("listing binding: %w", err)
		}
		// A gate the plan still wants stays while it is open: its id is a
		// function of its owner and blocker, so a fresh mint would write the
		// same row. One that was closed since is dropped, and the import mints
		// it again, open. Every row here carries this copy's stamp: the
		// populated-destination refusal above stops a binding holding any
		// other.
		plannedGates := make(map[beads.DepPair]bool, len(plan.boundary.Gates))
		for _, g := range plan.boundary.Gates {
			plannedGates[beads.DepPair{IssueID: g.Owner.ID, DependsOnID: g.Blocker}] = true
		}
		for _, b := range existing {
			key := beads.DepPair{IssueID: b.Metadata[beadmeta.CrossStoreGateOwnerMetadataKey], DependsOnID: b.Metadata[beadmeta.CrossStoreBlockerMetadataKey]}
			if _, row := want[b.ID]; !row && plannedGates[key] && hasLabel(b.Labels, dispatch.CrossStoreGateLabel) && b.Status == "open" && prepared.gates[key] == "" {
				prepared.gates[key] = b.ID
				prepared.kept[b.ID] = true
			}
		}
		prepared.stamped -= len(prepared.gates)
		for _, b := range existing {
			if prepared.kept[b.ID] {
				continue
			}
			if w, ok := want[b.ID]; ok && infraKeepStampedRow(*plan, w, b, gotDeps[b.ID], prepared.gates) {
				prepared.kept[b.ID] = true
				continue
			}
			drop = append(drop, b.ID)
		}
		between := func(d beads.Dep) bool {
			return prepared.kept[d.IssueID] && (prepared.kept[d.DependsOnID] || strings.HasPrefix(d.DependsOnID, "external:"))
		}
		reader, _ := beads.As[beads.DepMetadataReader](destination)
		batchReader, _ := beads.As[beads.DepMetadataBatchReader](destination)
		payloads, err := readInfraPayloads(batchReader, reader, gotDeps, between)
		if err != nil {
			return prepared, fmt.Errorf("reading the binding's edge payloads: %w", err)
		}
		for id, deps := range gotDeps {
			for _, d := range deps {
				if !between(d) {
					continue
				}
				pair := beads.DepPair{IssueID: id, DependsOnID: d.DependsOnID}
				prepared.edges[pair] = beads.DepWithPayload{Dep: d, Payload: payloads[pair]}
			}
		}
	} else {
		for _, b := range existing {
			drop = append(drop, b.ID)
		}
	}
	if len(drop) == 0 {
		return prepared, nil
	}
	// The binding is a SQLite store, which deletes in batches, as the copy
	// after this requires it to write in batches (importInfraSnapshot).
	deleter, ok := beads.As[beads.BatchDeleter](destination)
	if !ok {
		return prepared, fmt.Errorf("binding store %T cannot delete in batches, so the %d partial attempt row(s) in it cannot be cleared", destination, len(drop))
	}
	if err := deleter.DeleteBatch(drop); err != nil {
		return prepared, fmt.Errorf("clearing %d partial attempt row(s): %w", len(drop), err)
	}
	return prepared, nil
}

// infraDestinationPopulatedRefusal returns the refusal for a destination
// holding content this migration did not write, or nil when there is nothing in
// the way.
//
// Split out of prepareInfraDestination so the preflight rehearsal can run this
// exact predicate instead of a second copy of it. The preparer goes on to
// DELETE the stamped rows it clears, which a read-only path must not do, but
// the refusal itself is a pure function of what the destination holds — and a
// refusal that drifted between the rehearsal and the migration would clear a
// city inside the window that the migration then refuses.
func infraDestinationPopulatedRefusal(existing []beads.Bead) error {
	for _, b := range existing {
		switch stamp := b.Metadata[infraMigrationStampKey]; stamp {
		case config.StorageWorkBinding:
		case "":
			return fmt.Errorf("binding already holds %d beads including %s, which this migration did not write: refusing to overwrite a populated destination", len(existing), b.ID)
		default:
			// Another copy wrote it — a rig import stamps rig:<rig> — and the
			// binding may hold the only copy of that row.
			return fmt.Errorf("binding already holds %d beads including %s, which another copy wrote (%s=%s), not this city migration: refusing to overwrite a populated destination", len(existing), b.ID, infraMigrationStampKey, stamp)
		}
	}
	return nil
}

// infraDestinationPreflightRefusal reports what prepareInfraDestination would
// refuse, without creating anything.
//
// A database that is not on disk yet is not a refusal and is not opened: what
// prepareInfraDestination would do with it is create it, and there is nothing
// in a store that does not exist for the populated-destination check to find.
// The stat is also the precondition of the read-only opener below, which
// requires the file to already exist and never creates the directory — which is
// what keeps a rehearsal from answering its own question by leaving behind an
// empty store on a city that never cut over.
func infraDestinationPreflightRefusal(target infraBindingTarget) error {
	present, err := infraPathExists(target.Database)
	if err != nil {
		return fmt.Errorf("reading the binding database %s: %w", target.Database, err)
	}
	if !present {
		return nil
	}
	store, err := openInfraBindingReadOnly(target)
	if err != nil {
		return fmt.Errorf("opening the binding %q at %s: %w", target.Binding, target.Database, err)
	}
	defer closeBeadStoreHandle(store) //nolint:errcheck // best-effort close
	existing, err := store.List(beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		return fmt.Errorf("listing the binding %s: %w", target.Database, err)
	}
	return infraDestinationPopulatedRefusal(existing)
}

// importInfraSnapshot copies rows into the destination with their ids preserved,
// each carrying its record of the boundary edges not copied, then writes the
// edges the cross-boundary plan copies (both ends moved, or an external:
// reference), each carrying the payload the source holds for it, then mints
// the plan's cross-store gates. No edge onto a row that stays is written.
func importInfraSnapshot(destination beads.Store, plan infraCopyPlan, prepared infraPrepared, clock infraEngineClock) (int, error) {
	var create []beads.Bead
	for _, b := range plan.rows {
		if !prepared.kept[b.ID] {
			create = append(create, plan.plannedRow(b))
		}
	}
	var edges []beads.DepWithPayload
	for _, e := range plan.copiedEdges() {
		if held, ok := prepared.edges[beads.DepPair{IssueID: e.IssueID, DependsOnID: e.DependsOnID}]; ok && held.Type == e.Type && held.Payload == e.Payload {
			continue
		}
		edges = append(edges, e)
	}
	// The binding is a SQLite store, which writes in batches; any other
	// destination is refused rather than copied into by an untested path.
	creator, batchRows := beads.As[beads.ForeignIDBatchCreator](destination)
	writer, batchEdges := beads.As[beads.DepBatchWriter](destination)
	if !batchRows || !batchEdges {
		return 0, fmt.Errorf("binding store %T cannot create rows and edges in batches", destination)
	}
	err := runInfraBatches(clock, "copying rows", len(create), infraCopyRowBatch, func(start, end int) error {
		if err := creator.CreateWithForeignIDBatch(create[start:end]); err != nil {
			return fmt.Errorf("importing beads %s..%s: %w", create[start].ID, create[end-1].ID, err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	err = runInfraBatches(clock, "copying edges", len(edges), infraCopyEdgeBatch, func(start, end int) error {
		if err := writer.DepAddBatch(edges[start:end]); err != nil {
			return fmt.Errorf("importing deps %s -> %s .. %s -> %s: %w", edges[start].IssueID, edges[start].DependsOnID, edges[end-1].IssueID, edges[end-1].DependsOnID, err)
		}
		return nil
	})
	if err != nil {
		return len(create), err
	}
	// The gates (D9): each open blocks edge onto work that stays becomes an
	// S3b gate in the binding and a same-store edge owner -> gate. A gate's
	// id is a function of its owner and blocker. Prepare kept each open one
	// an earlier run minted (prepared.gates), which is not minted again; any
	// other it deleted, and that one is minted again under the same id. A kept
	// owner -> gate edge is kept only as planned, blocks with no payload, as a
	// copied edge is: DepAdd rewrites any other in place, type and payload.
	gates := plan.boundary.Gates
	err = runInfraBatches(clock, "minting gates", len(gates), infraCopyEdgeBatch, func(start, end int) error {
		for _, g := range gates[start:end] {
			key := beads.DepPair{IssueID: g.Owner.ID, DependsOnID: g.Blocker}
			gateID := prepared.gates[key]
			if gateID == "" {
				gate, err := createRigImportGate(destination, config.StorageWorkBinding, "", g)
				if err != nil {
					return err
				}
				gateID = gate.ID
			}
			if held, ok := prepared.edges[beads.DepPair{IssueID: g.Owner.ID, DependsOnID: gateID}]; ok && held.Type == "blocks" && held.Payload == "" {
				continue
			}
			if err := destination.DepAdd(g.Owner.ID, gateID, "blocks"); err != nil {
				return fmt.Errorf("holding %s on its cross-store gate %s: %w", g.Owner.ID, gateID, err)
			}
		}
		return nil
	})
	if err != nil {
		return len(create), err
	}
	return len(create), nil
}

// infraMigrationRow returns the form of b that is safe to create in the
// destination: the provenance stamp added, and the create-time dependency
// shorthands stripped, without mutating the caller's bead or its maps.
//
// Stripping matters. A store's Create derives dep rows from Dependencies (or,
// failing that, Needs), and a source bead carries edges pointing at work beads
// the destination does not own — creating them here would leave dangling
// cross-boundary rows. The explicit within-infra pass in importInfraSnapshot is
// the only thing that writes edges, and the source's own materialized dep rows
// are what it reads, so nothing is lost.
func infraMigrationRow(b beads.Bead) beads.Bead {
	metadata := cloneBeadMetadata(b.Metadata)
	metadata[infraMigrationStampKey] = config.StorageWorkBinding
	b.Metadata = metadata
	b.Dependencies = nil
	b.Needs = nil
	// IsBlocked is stripped, not copied. It is bd's DENORMALIZED readiness
	// projection, and the destination does not recompute it — SQLiteStore
	// round-trips the field through bead_json and serves back whatever was
	// written, while CachingStore.cachedBeadReady PREFERS a non-nil IsBlocked
	// over dependency-derived readiness. So a copied value would be authoritative
	// and permanent.
	//
	// Copying it faithfully would still be wrong. The source's value was computed
	// by bd over the WHOLE graph, including edges to work beads; the binding holds
	// only the within-infra edges. A session bead blocked at copy time by a work
	// bead would be frozen blocked in the binding forever, with nothing to unblock
	// it. Nil is the documented "store did not provide the projection, fall back
	// to dependency-derived readiness" (beads.Bead.IsBlocked), and the dep rows
	// that fallback reads ARE witnessed bidirectionally by verifyInfraCopy.
	b.IsBlocked = nil
	// A hold bd keeps in the status crosses as a parked hold.
	return infraCarryParkedHold(b)
}

// verifyInfraCopy is the equality stage: the destination must hold exactly the
// source's infrastructure slice — every row readable with its identity, lifecycle, and
// routing fields intact, no row the copy invented, and every within-infra dep
// edge present. It runs before the marker, so a mismatch leaves the city on the
// retained source rather than routing reads at a store that lost something.
//
// On success it returns the sorted ids it proved present, which is the content
// of the copy manifest. Returning them rather than re-deriving them elsewhere
// is what keeps the manifest a record of the PROVEN set: any later re-read
// could see a source that has moved on.
//
// The source is re-read here rather than compared against the snapshot the copy
// was derived from. A bead written to the work store while the copy was running
// is in the source and not in the destination; comparing against the snapshot
// would not see it, and the marker would then bless a copy that stranded it —
// the same silent loss the equality stage exists to catch. Re-reading turns
// that into a refusal, and the next boot converges against a quiet source.
//
// The destination arrives as an OPENER rather than as a store, and that is the
// point. The copy's writing handle is closed before this runs and the database
// is opened again here, so what the marker attests to is the bytes on disk — the
// same bytes the runtime binding will open — and not a warm connection that
// could answer out of state the file does not carry. Taking a beads.Store would
// make handing the writer back in a one-line refactor away, and the resulting
// proof would look identical while proving something weaker.
//
// plan is the copy's boundary decisions (D9): each row carries the plan's
// record of its boundary edges, an external: reference a row holds is copied,
// and the binding holds exactly the plan's gates besides the rows, each with
// its owner's edge onto it. The gates are returned too, for the manifest and
// the operator. A zero plan expects none of them.
func verifyInfraCopy(openDestination func() (beads.Store, error), source beads.Store, plan infraCopyPlan) ([]string, []infraMintedGate, error) {
	rows, err := readInfraSnapshot(source)
	if err != nil {
		return nil, nil, err
	}
	infraIDs := make(map[string]bool, len(rows))
	proven := make([]string, 0, len(rows))
	for _, b := range rows {
		infraIDs[b.ID] = true
		proven = append(proven, b.ID)
	}
	sort.Strings(proven)
	destination, err := openDestination()
	if err != nil {
		return nil, nil, fmt.Errorf("reopening the binding for the equality stage: %w", err)
	}
	defer func() { _ = closeBeadStoreHandle(destination) }()
	// Equality is bidirectional: the destination must hold the source's infra
	// slice, the plan's gates, and nothing else, so a row the copy invented
	// is caught too. One list of each side, compared row by row, not a read
	// per row.
	copied, err := destination.List(beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		return nil, nil, fmt.Errorf("listing binding: %w", err)
	}
	wantGates := make(map[beads.DepPair]bool, len(plan.boundary.Gates))
	for _, g := range plan.boundary.Gates {
		wantGates[beads.DepPair{IssueID: g.Owner.ID, DependsOnID: g.Blocker}] = true
	}
	held := make(map[string]beads.Bead, len(copied))
	gateOwner, gateBlocker := map[string]string{}, map[string]string{} // gate id -> owner, blocker
	for _, b := range copied {
		if infraIDs[b.ID] {
			held[b.ID] = b
			continue
		}
		owner, blocker := b.Metadata[beadmeta.CrossStoreGateOwnerMetadataKey], b.Metadata[beadmeta.CrossStoreBlockerMetadataKey]
		key := beads.DepPair{IssueID: owner, DependsOnID: blocker}
		if !hasLabel(b.Labels, dispatch.CrossStoreGateLabel) || b.Metadata[infraMigrationStampKey] != config.StorageWorkBinding || !wantGates[key] {
			return nil, nil, fmt.Errorf("binding holds %s, which the work store's infrastructure slice does not", b.ID)
		}
		if b.Status != "open" {
			return nil, nil, fmt.Errorf("cross-store gate %s for %s is %s in the binding, want open", b.ID, owner, b.Status)
		}
		delete(wantGates, key)
		gateOwner[b.ID], gateBlocker[b.ID] = owner, blocker
	}
	if len(wantGates) > 0 {
		missing := make([]string, 0, len(wantGates))
		for k := range wantGates {
			missing = append(missing, k.IssueID+" on "+k.DependsOnID)
		}
		sort.Strings(missing)
		return nil, nil, fmt.Errorf("binding is missing the cross-store gate(s) the copy planned: %s", strings.Join(missing, ", "))
	}
	if len(held) != len(rows) {
		return nil, nil, fmt.Errorf("binding holds %d beads, want %d", len(held), len(rows))
	}
	for _, want := range rows {
		got, ok := held[want.ID]
		if !ok {
			return nil, nil, fmt.Errorf("bead %s missing from binding", want.ID)
		}
		if diff := beadCopyDifference(withInfraCrossEdgeRecords(infraCarryParkedHold(want), plan.boundary.Records[want.ID]), got); diff != "" {
			return nil, nil, fmt.Errorf("bead %s differs after copy: %s", want.ID, diff)
		}
		if diff := infraCopyClassDifference(want, got); diff != "" {
			return nil, nil, fmt.Errorf("bead %s %s", want.ID, diff)
		}
	}
	// The edges of both sides, in batches where the store lists them so.
	srcLister, _ := beads.As[beads.DependencyBatchLister](source)
	wantDeps, err := readInfraDownEdges(srcLister, source, proven)
	if err != nil {
		return nil, nil, fmt.Errorf("re-listing deps: %w", err)
	}
	dstLister, _ := beads.As[beads.DependencyBatchLister](destination)
	gotDeps, err := readInfraDownEdges(dstLister, destination, proven)
	if err != nil {
		return nil, nil, fmt.Errorf("listing copied deps: %w", err)
	}
	// What the copy carries from a row: its edges onto infrastructure rows,
	// an external: reference when the plan copies those, and its edge onto
	// each gate it owns.
	carried := make(map[string]bool, len(infraIDs)+len(gateOwner))
	for id := range infraIDs {
		carried[id] = true
	}
	if plan.copied != nil {
		for _, id := range proven {
			for _, d := range wantDeps[id] {
				if strings.HasPrefix(d.DependsOnID, "external:") {
					carried[d.DependsOnID] = true
				}
			}
		}
	}
	gateIDs := sortedMapKeys(gateOwner)
	minted := make([]infraMintedGate, 0, len(gateIDs))
	for _, gateID := range gateIDs {
		minted = append(minted, infraMintedGate{ID: gateID, Owner: gateOwner[gateID], Blocker: gateBlocker[gateID]})
		owner := gateOwner[gateID]
		carried[gateID] = true
		wantDeps[owner] = append(wantDeps[owner], beads.Dep{IssueID: owner, DependsOnID: gateID, Type: "blocks"})
	}
	for _, id := range proven {
		if diff := infraDepDifference(id, wantDeps[id], gotDeps[id], carried); diff != "" {
			return nil, nil, errors.New(diff)
		}
	}
	// And their payloads, both directions. A payload-blind source declares
	// none; a binding that cannot be asked is refused.
	dstReader, dstAsks := beads.As[beads.DepMetadataReader](destination)
	if !dstAsks {
		return nil, nil, fmt.Errorf("binding store %T cannot report the payloads on its dependency edges: %w", destination, beads.ErrDepMetadataUnsupported)
	}
	// A gate edge is the binding's own: the source holds no payload for it.
	internal := func(d beads.Dep) bool {
		_, gate := gateOwner[d.DependsOnID]
		return carried[d.DependsOnID] && !gate
	}
	want := map[beads.DepPair]string{}
	if _, blind := beads.DepMetadataAbsent(source); !blind {
		srcReader, _ := beads.As[beads.DepMetadataReader](source)
		srcBatch, _ := beads.As[beads.DepMetadataBatchReader](source)
		if want, err = readInfraPayloads(srcBatch, srcReader, wantDeps, internal); err != nil {
			return nil, nil, fmt.Errorf("re-reading the work store's edge payloads: %w", err)
		}
	}
	dstBatch, _ := beads.As[beads.DepMetadataBatchReader](destination)
	got, err := readInfraPayloads(dstBatch, dstReader, gotDeps, func(beads.Dep) bool { return true })
	if err != nil {
		return nil, nil, fmt.Errorf("reading the binding's edge payloads: %w", err)
	}
	for _, id := range proven {
		if diff := infraPayloadDifference(id, wantDeps[id], gotDeps[id], carried, want, got); diff != "" {
			return nil, nil, errors.New(diff)
		}
	}
	return proven, minted, nil
}

// infraFormatEdgePayload renders an edge payload for a difference message,
// spelling absence as a word rather than as an empty pair of quotes an operator
// would have to tell apart from a payload that is genuinely empty.
func infraFormatEdgePayload(edge infraEdgePayload) string {
	if !edge.Carried {
		return "no payload"
	}
	return strconv.Quote(edge.Payload)
}

// beadCopyDifference returns a human-readable description of the first field
// that did not survive the copy, or "" when the copy is faithful.
//
// It witnesses every durable field of beads.Bead. The five it does not are named
// individually, with the reason each cannot be a witness, in
// beadCopyExemptFields, and TestBeadCopyDifferenceWitnessesEveryDurableField
// guards that list against the struct by reflection so a field added to
// beads.Bead is either compared here or exempted there — never silently
// unwitnessed. The guard exists because the failure mode is the worst one this
// migration has available: a copy that dropped a field nothing compares PASSES
// the equality stage, gets a convergence marker, and the city then routes every
// infra read at a binding missing state the retained source still holds. Three
// of the six fields this stage used to ignore are load-bearing on their own —
// DeferUntil gates readiness, Priority orders ready work, NoHistory routes the
// storage tier — and Description is simply the bead's body.
//
// Timestamps compare at second resolution because the source truncates there:
// the work store persists at second granularity, so exact equality is not a
// property any copy between these two stores can promise. A zero source
// timestamp is exempt for the mirror-image reason — the destination's
// normalizeCreate backfills a zero CreatedAt from the clock and a zero UpdatedAt
// from CreatedAt, so a legacy bead's absent timestamp cannot survive as absent
// and comparing it would refuse every copy that carried one.
func beadCopyDifference(want, got beads.Bead) string {
	switch {
	// Asserted on the destination alone, whatever the source carried:
	// infraMigrationRow strips IsBlocked precisely because the destination does
	// not recompute it and CachingStore prefers it over dependency-derived
	// readiness. A non-nil value here is a projection the binding would serve
	// forever and nothing would ever correct.
	case got.IsBlocked != nil:
		return fmt.Sprintf("binding carries is_blocked=%v; the copy strips it so readiness falls back to the dep rows this stage witnesses", *got.IsBlocked)
	case want.ID != got.ID:
		return fmt.Sprintf("id %q != %q", want.ID, got.ID)
	case want.Title != got.Title:
		return fmt.Sprintf("title %q != %q", want.Title, got.Title)
	case want.Status != got.Status:
		return fmt.Sprintf("status %q != %q", want.Status, got.Status)
	case want.Type != got.Type:
		return fmt.Sprintf("type %q != %q", want.Type, got.Type)
	case want.Description != got.Description:
		return fmt.Sprintf("description %q != %q", want.Description, got.Description)
	case !beadCopyEqualInt(want.Priority, got.Priority):
		return fmt.Sprintf("priority %s != %s", beadCopyFormatInt(want.Priority), beadCopyFormatInt(got.Priority))
	case want.Assignee != got.Assignee:
		return fmt.Sprintf("assignee %q != %q", want.Assignee, got.Assignee)
	case want.From != got.From:
		return fmt.Sprintf("from %q != %q", want.From, got.From)
	case want.ParentID != got.ParentID:
		return fmt.Sprintf("parent %q != %q", want.ParentID, got.ParentID)
	case want.Ref != got.Ref:
		return fmt.Sprintf("ref %q != %q", want.Ref, got.Ref)
	// Ephemeral and NoHistory are the two tier-routing bits. A copy that lost
	// either lands the row in a tier its readers do not query.
	case want.Ephemeral != got.Ephemeral:
		return fmt.Sprintf("ephemeral %v != %v", want.Ephemeral, got.Ephemeral)
	case want.NoHistory != got.NoHistory:
		return fmt.Sprintf("no_history %v != %v", want.NoHistory, got.NoHistory)
	// Creation time drives retention and every age-based gate downstream, so a
	// copy that re-stamped it is a failed copy.
	case !want.CreatedAt.IsZero() && want.CreatedAt.Unix() != got.CreatedAt.Unix():
		return fmt.Sprintf("created_at %s != %s", want.CreatedAt.UTC(), got.CreatedAt.UTC())
	case !want.UpdatedAt.IsZero() && want.UpdatedAt.Unix() != got.UpdatedAt.Unix():
		return fmt.Sprintf("updated_at %s != %s", want.UpdatedAt.UTC(), got.UpdatedAt.UTC())
	// DeferUntil hides a bead from every ready and claimable view until it
	// passes. A copy that dropped it makes deferred work instantly claimable;
	// one that invented it hides ready work indefinitely.
	case !beadCopyEqualInstant(want.DeferUntil, got.DeferUntil):
		return fmt.Sprintf("defer_until %s != %s", beadCopyFormatInstant(want.DeferUntil), beadCopyFormatInstant(got.DeferUntil))
	// CloseReason is the only record of why a closed bead closed: bd keeps it
	// in its own column rather than metadata, so a copy that dropped it loses
	// the reason outright. The destination round-trips it through bead_json.
	case want.CloseReason != got.CloseReason:
		return fmt.Sprintf("close_reason %q != %q", want.CloseReason, got.CloseReason)
	}
	if diff := stringSetDifference("label", want.Labels, got.Labels); diff != "" {
		return diff
	}
	return stringMapDifference("metadata", want.Metadata, got.Metadata, infraMigrationStampKey)
}

// infraCopyClassDifference reports a copied row whose coordclass routing changed
// in the crossing, or "" when it did not.
//
// Every input coordclass.Classify reads — type, labels, metadata — is also a
// field beadCopyDifference witnesses, so on today's equality stage no real copy
// can reach this check. It is kept anyway because the property is worth stating
// in its own terms rather than as a side effect of another comparison: the infra
// binding is the store five classes of reader route to, and a row that arrives
// answering to a different class than it left with is unreachable to the
// subsystem that owns it. The work arm is the one that must never be wrong —
// work does not live in this binding at all.
func infraCopyClassDifference(want, got beads.Bead) string {
	wantClass, gotClass := coordclass.Classify(want), coordclass.Classify(got)
	if gotClass == coordclass.ClassWork {
		return fmt.Sprintf("classifies as %s on the binding; work never crosses", gotClass)
	}
	if wantClass != gotClass {
		return fmt.Sprintf("classifies as %s on the binding but %s in the work store", gotClass, wantClass)
	}
	return ""
}

// infraDepDifference compares one bead's outbound dep edges in both directions,
// returning the first defect or "".
//
// The forward direction is the copy's own contract: every within-infra edge the
// source has must be on the destination. The reverse direction is the one a
// one-directional check misses, and it is not a theoretical worry — a fabricated
// blocks edge changes what the destination reports ready, so a copy that
// invented one silently changes the city's scheduling.
//
// Two asymmetries are deliberate. Cross-boundary edges into work are skipped in
// the forward direction because importInfraSnapshot does not re-add them (the
// destination owns no row for the far endpoint); they are NOT skipped in the
// reverse direction, because nothing in this migration writes one, so a
// destination that has one did not get it from here. And a dep type is compared
// only when both sides carry one: the destination normalizes an empty type to
// its own default, so an empty source type is evidence of nothing.
//
// # The edge payload is witnessed next door, not here
//
// The source's dependency rows carry a metadata JSON column, written in
// production by every formula step with a waits_for gate. It is not a field of
// beads.Dep — it is a sidecar reached by asking a store about one pair — so no
// comparison over this struct can see it, and the field-sync guard over
// beads.Dep cannot cover it either. infraPayloadDifference witnesses it,
// both directions, on the same edges this function compares structurally.
//
// Splitting them is deliberate: this one is a pure function of two edge slices
// and stays testable as such, while the payload comparison has to read both
// stores and can fail. Folding the reads in here would give every caller —
// including the recovery path, which compares edges it did not write — an error
// return it has nothing to do with.
func infraDepDifference(id string, wantDeps, gotDeps []beads.Dep, infraIDs map[string]bool) string {
	wantTypes := make(map[string][]string, len(wantDeps))
	for _, d := range wantDeps {
		if !infraIDs[d.DependsOnID] {
			continue
		}
		wantTypes[d.DependsOnID] = append(wantTypes[d.DependsOnID], d.Type)
	}
	gotTypes := make(map[string][]string, len(gotDeps))
	for _, d := range gotDeps {
		gotTypes[d.DependsOnID] = append(gotTypes[d.DependsOnID], d.Type)
	}
	for _, dependsOn := range sortedMapKeys(wantTypes) {
		if _, ok := gotTypes[dependsOn]; !ok {
			return fmt.Sprintf("dep %s -> %s missing from binding", id, dependsOn)
		}
	}
	for _, dependsOn := range sortedMapKeys(gotTypes) {
		want, ok := wantTypes[dependsOn]
		if !ok {
			return fmt.Sprintf("binding holds dep %s -> %s, which the work store does not", id, dependsOn)
		}
		for _, kind := range gotTypes[dependsOn] {
			if kind == "" || slices.Contains(want, kind) || slices.Contains(want, "") {
				continue
			}
			return fmt.Sprintf("dep %s -> %s crossed as %q, want one of %q", id, dependsOn, kind, want)
		}
	}
	return ""
}

// sortedMapKeys returns m's keys in order, so a difference message names the
// same field on every run rather than whichever one map iteration reached first.
func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// beadCopyEqualInt reports whether two optional ints hold the same value,
// treating unset and set-to-zero as different: bd's priority column is nullable
// and an unset priority is not priority 0.
func beadCopyEqualInt(want, got *int) bool {
	if want == nil || got == nil {
		return want == got
	}
	return *want == *got
}

// beadCopyFormatInt renders an optional int for a difference message.
func beadCopyFormatInt(v *int) string {
	if v == nil {
		return "unset"
	}
	return strconv.Itoa(*v)
}

// beadCopyEqualInstant reports whether two optional timestamps name the same
// second. Second resolution for the same reason CreatedAt uses it: the source
// persists at second granularity.
func beadCopyEqualInstant(want, got *time.Time) bool {
	if want == nil || got == nil {
		return want == got
	}
	return want.Unix() == got.Unix()
}

// beadCopyFormatInstant renders an optional timestamp for a difference message.
func beadCopyFormatInstant(v *time.Time) string {
	if v == nil {
		return "unset"
	}
	return v.UTC().String()
}

// stringSetDifference reports the first difference between two string sets in
// EITHER direction — order is not part of the copy contract, but membership is
// both ways. A subset-only comparison would let the copy invent a label, and an
// invented label is state no reader can attribute to the source.
func stringSetDifference(kind string, want, got []string) string {
	have := make(map[string]bool, len(got))
	for _, v := range got {
		have[v] = true
	}
	wanted := make(map[string]bool, len(want))
	for _, v := range want {
		wanted[v] = true
	}
	for _, v := range want {
		if !have[v] {
			return fmt.Sprintf("%s %q missing", kind, v)
		}
	}
	for _, v := range got {
		if !wanted[v] {
			return fmt.Sprintf("%s %q was invented by the copy", kind, v)
		}
	}
	return ""
}

// stringMapDifference reports the first difference between two string maps in
// EITHER direction, ignoring one exempt key.
//
// Both directions, and on key PRESENCE rather than value alone: absent and
// present-but-empty are different states, so a value-only comparison would let
// the copy invent a key as long as it left the value empty.
//
// The exemption is the migration's own provenance stamp, which is on every
// destination row by construction and on no source row that was not itself
// migrated. It is exempt in the forward direction too: infraMigrationRow
// overwrites a stamp the source already carries, so a re-migrated city would
// otherwise fail equality on the one key the migration itself controls.
func stringMapDifference(kind string, want, got beads.StringMap, exempt string) string {
	for _, key := range sortedMapKeys(want) {
		if key == exempt {
			continue
		}
		value, ok := got[key]
		if !ok {
			return fmt.Sprintf("%s %q missing", kind, key)
		}
		if value != want[key] {
			return fmt.Sprintf("%s %q %q != %q", kind, key, want[key], value)
		}
	}
	for _, key := range sortedMapKeys(got) {
		if key == exempt {
			continue
		}
		if _, ok := want[key]; !ok {
			return fmt.Sprintf("%s %q was invented by the copy", kind, key)
		}
	}
	return ""
}

// writeInfraMigratedMarker records convergence atomically (temp + rename) so a
// crash mid-write can never leave a truncated marker that reads as present.
//
// It is not self-certifying: writeInfraCopyManifest has already recorded what
// the copy was proven to deliver, and every later boot re-checks containment
// against that record rather than reading convergence off this file.
//
// A leading line records the work store the binding was converged from
// (storage_store_identity.go), so a later boot against a different work store
// in the same directory refuses instead of serving this one's state.
func writeInfraMigratedMarker(target infraBindingTarget, workStore workStoreIdentity) error {
	if err := os.MkdirAll(target.Root, 0o755); err != nil {
		return fmt.Errorf("writing infra migrated marker: %w", err)
	}
	tmp, err := os.CreateTemp(target.Root, infraMigratedMarkerName+".tmp-*")
	if err != nil {
		return fmt.Errorf("writing infra migrated marker: %w", err)
	}
	name := tmp.Name()
	cleanup := func(cause error) error {
		_ = os.Remove(name)
		return fmt.Errorf("writing infra migrated marker: %w", cause)
	}
	// The identity line goes first: every gc reads the marker's write time as
	// the LAST field of the file (readInfraMarkerBound), older binaries
	// included, so the time line stays last.
	if !workStore.empty() {
		if _, err := fmt.Fprintf(tmp, "%s%s\n", workStoreIdentityLinePrefix, workStore); err != nil {
			_ = tmp.Close()
			return cleanup(err)
		}
	}
	if _, err := fmt.Fprintf(tmp, "infrastructure classes migrated to binding %s (%s) %s\n", target.Binding, target.Database, time.Now().UTC().Format(time.RFC3339)); err != nil {
		_ = tmp.Close()
		return cleanup(err)
	}
	if err := tmp.Close(); err != nil {
		return cleanup(err)
	}
	if err := infraMigrationRename(name, target.MarkerPath()); err != nil {
		return cleanup(err)
	}
	return nil
}
