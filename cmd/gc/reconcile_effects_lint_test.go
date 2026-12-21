package main

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/session"
)

// The effects' write lint (CONTRACT v5 R3, I24): effect and step files reach
// the store only through fencedWriter, start no runtime through legacy's
// start path, and call no provider verb directly (effectProviderVerbs).
// C4c2's identity lint (reconcile_identity_lint_test.go) bans the identity
// env keys in every v2 file; C6a extends this one to the stop-request keys.

// effectBannedMethods are the blind writers. Any selector naming one is
// banned, a method value included:
//   - the unconditional session.Store methods;
//   - the session.Store verbs that fall back to a blind write when no
//     conditional writer resolves (fencedWriter wraps the safe ones);
//   - the plain beads.Store mutators;
//   - the start-commit whose premise admits state=asleep (v5 S2);
//   - the session.Store creates, wake, #46 episode save and wait-bead
//     writers;
//   - the runtime stops that skip the destructive fence (v5 O2);
//   - the operator's content hold writers and its batch item (OJ-19), which
//     no effect or step writes.
var effectBannedMethods = []string{
	"ApplyPatch", "ApplyPatchInfo", "UpdateMetadataInfo", "SetMetadata", "SetMetadataBatch", "SetMarker", "SetState",
	"Sleep", "SetWaitHold", "SetPinAwake", "RecordCurrentBead", "RecordCurrentBeadWithRoot",
	"SetCurrentClaim", "SetStatusOpen", "RepairType", "RepairTypeBestEffort", "SetLocalString", "CloseWithoutReason",
	"UpdateMetadataFenced", "ApplyPatchIfLifecycleUnchanged", "WithPendingCreateRollback", "CommitClose",
	"RollbackPendingCreateAtomically", "CloseWithMetadataIfMatch", "ApplyPatchIfLifecycleUnchangedUnder",
	"RollbackPendingCreateAtomicallyUnder", "CommitStartedIfCurrentUnder", "Commit",
	"Create", "Update", "Close", "Reopen", "CloseAll", "Delete", "Tx", "DepAdd", "DepRemove",
	"CommitStartedIfCurrent",
	"WakeSession", "RequestWakeUnlessHeld", "ResumeHeld", "OperatorSuspend", "ApplyDisposition", "ApplyDispositionFresh", "ApplySleep", "ApplyLifecycle", "CreateSession", "CreateSessionInfo", "SaveStartupHealthEpisode",
	"CreateWait", "CancelWait", "CancelWaits", "ExpireWait", "FailWait", "CloseWaitFromNudge", "FailWaitFromNudge",
	"MarkWaitReady", "MarkWaitReadyForRedelivery", "SetWaitNudgeID", "RetryClosedWait", "ReassignWaits",
	"StopUnattendedSession", "StopForCleanup",
	"SetContentHold", "ContentHoldItem", "ClearContentHold",
	"MintIncarnation", "ConfirmIncarnation", // the Manager's and legacy's mint: a v2 effect mints in its own CAS section
	// CaptureCopilotTranscript is the Copilot sessionStart hook's identity write, a hook-only CAS no effect or step invokes.
	"CaptureCopilotTranscript",
	"NewStore", // session.NewStore: the raw session front door
}

// effectBannedFuncs are package functions: the raw session front door, and
// legacy's start path (D-3, I24), since v2 calls the provider Start directly
// with FreshOnly.
var effectBannedFuncs = []string{
	"sessionFrontDoor",
	"preWakeCommit", "prepareStartCandidateForCity", "startPreparedStartCandidate", "runPreparedStartCandidate",
}

// effectLintAllowed are the named exceptions: in reconcile_steps_*.go only,
// the body of the function named by the key ("Recv.Name" for a method) may
// use the banned names listed. Each is a v5 R1 exception or a fenced write
// that checks its own writer, never a weakened ban.
var effectLintAllowed = map[string][]string{
	// K1's waits step hands legacy's wait pass a session front door: its only
	// session-row writes are the advisory wait-lookup-cap stamp (R1
	// exception 4) and clearSessionWaitHoldFenced (C8a). §13's K1 waits row
	// permits it these idempotent wait-bead writers (STALE-READ R22).
	"externalReadsLane.waits": {
		"NewStore", "CloseWaitFromNudge", "CancelWait", "ExpireWait", "FailWait", "FailWaitFromNudge",
		"MarkWaitReady", "SetWaitNudgeID",
	},
	// The execution backstop reads the row fresh through the front door
	// before posting its drain request to the planner; it writes nothing
	// (C8b).
	"externalReadsLane.requestExecutionStalled": {"sessionFrontDoor"},
}

// effectProviderVerbs are the runtime.Provider verbs an effect or step never
// calls on a provider directly: destructive calls go through the fence
// (fenceDestructive, stopFenced) or a SessionObjectKiller, and only the
// start effect starts a runtime. Every verb takes the runtime name, so a
// call with no arguments (a timer's Stop) is not one; a selector that is not
// called (a field such as Start) is not one either, nor is a package
// function (session.KillPendingPatch). Any method named Kill* is one too
// (effectProviderVerb; STALE-READ M4).
var effectProviderVerbs = []string{"Start", "Stop", "SetMeta", "Nudge", "Interrupt", "KillCorpseObject", "KillZombieObject", "Relaunch", "ClearScrollback"}

// effectProviderVerb reports whether a called method name is a provider
// verb: one listed, or any Kill*.
func effectProviderVerb(name string) bool {
	return slices.Contains(effectProviderVerbs, name) || strings.HasPrefix(name, "Kill")
}

// effectProviderAllowed are the functions ("Recv.Name" for a method), in
// effect and step files alike, whose body may call the verbs listed. The
// fence helpers live outside the linted files today; their entries keep
// them allowed wherever they live. fenceDestructive and the
// SessionObjectKiller kills call no verb.
var effectProviderAllowed = map[string][]string{
	"startLaunch": {"Start"}, // the start effect's launch Call: the FreshOnly provider Start (C5a1)
	"stopFenced":  {"Stop"},  // the fenced leaf's Stop, then C8.8
	// The corpse and zombie kills: by exact session object (re-checked
	// server-side) on the read's leaf, L3 re-read just before (v5 F2, D3).
	"killCorpse":   {"KillCorpseObject", "KillZombieObject"},
	"killDead":     {"KillCorpseObject", "KillZombieObject"},
	"removeCorpse": {"KillCorpseObject"},
	"relaunchCall": {"Relaunch"},        // under the lease record, L3 re-read just before (C8.7)
	"stopCall":     {"ClearScrollback"}, // legacy's best-effort clear after a fenced idle stop proceeded
}

// effectTxOnly are the effect mechanics only the transaction
// (reconcile_effect_tx.go) calls: the locks, runTx itself, fencedWriter's
// verbs (EFFECT-STRUCTURE §2.1) and the conditional writer they use. An effect or step file naming one is an
// effect assembling its own mechanics again.
var effectTxOnly = []string{
	"lockRuntimeName", "WithSessionMutationLock", "withRowMutationLock", "runTx",
	"casRow", "closeRow", "updateMetadataFenced", "updateRowFenced", "closePremise", "closeWithTerminalPatch", "rollbackPendingCreate",
	"UpdateIfMatch", "ResolveConditionalWriter",
}

// effectTxOnlyAllowed are the functions outside the transaction whose body
// may name the mechanics listed: K1's wait-hold clear, a step's fenced
// decide-and-CAS with its own retries (C8a).
var effectTxOnlyAllowed = map[string][]string{
	"clearSessionWaitHoldFenced": {"updateMetadataFenced"},
}

// lintEffectSource returns one "file:line: name" per banned reference in
// src, parsed as path.
func lintEffectSource(t *testing.T, path string, src any) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	steps := strings.HasPrefix(filepath.Base(path), "reconcile_steps_")
	tx := filepath.Base(path) == "reconcile_effect_tx.go"
	imports := map[string]bool{} // the file's package names: a package function is no provider verb
	for _, imp := range file.Imports {
		name := strings.Trim(imp.Path.Value, `"`)
		name = name[strings.LastIndex(name, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		imports[name] = true
	}
	var out []string
	for _, decl := range file.Decls {
		var allowed, verbs, mechanics []string
		if fn, ok := decl.(*ast.FuncDecl); ok {
			if steps {
				allowed = effectLintAllowed[funcDeclName(fn)]
			}
			verbs, mechanics = effectProviderAllowed[funcDeclName(fn)], effectTxOnlyAllowed[funcDeclName(fn)]
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			var name string
			switch n := n.(type) {
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && len(n.Args) > 0 && !isPackageSelector(sel, imports) &&
					effectProviderVerb(sel.Sel.Name) && !slices.Contains(verbs, sel.Sel.Name) {
					out = append(out, fmt.Sprintf("%s: provider %s", fset.Position(n.Pos()), sel.Sel.Name))
				}
			case *ast.SelectorExpr:
				if slices.Contains(effectBannedMethods, n.Sel.Name) {
					name = n.Sel.Name
				}
			case *ast.Ident:
				if slices.Contains(effectBannedFuncs, n.Name) {
					name = n.Name
				}
				if !tx && slices.Contains(effectTxOnly, n.Name) && !slices.Contains(mechanics, n.Name) {
					out = append(out, fmt.Sprintf("%s: mechanics %s", fset.Position(n.Pos()), n.Name))
				}
			}
			if name != "" && !slices.Contains(allowed, name) {
				out = append(out, fmt.Sprintf("%s: %s", fset.Position(n.Pos()), name))
			}
			return true
		})
	}
	return out
}

// isPackageSelector reports a selector on an imported package's name.
func isPackageSelector(sel *ast.SelectorExpr, imports map[string]bool) bool {
	id, ok := sel.X.(*ast.Ident)
	return ok && imports[id.Name]
}

// funcDeclName is fn's name, "Recv.Name" for a method.
func funcDeclName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	recv := fn.Recv.List[0].Type
	if star, ok := recv.(*ast.StarExpr); ok {
		recv = star.X
	}
	if id, ok := recv.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

// effectLintFiles are the files the lint covers: the effects, the steps,
// and the session fence, where the destructive calls live (stopFenced;
// STALE-READ M4).
func effectLintFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, pattern := range []string{"reconcile_effect_*.go", "reconcile_steps_*.go", "reconcile_session_fence.go"} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			if !strings.HasSuffix(m, "_test.go") {
				files = append(files, m)
			}
		}
	}
	return files
}

// Kills a lint that matches nothing, a banned name dropped from it, an
// allowlist that leaks outside its function or its files, and a blind write
// in an effect or step: a generated fixture with one line per banned name
// trips each, each allowlisted function's own banned names pass only in a
// step file, and the effect and step files trip none.
func TestEffectLintBansBlindWrites(t *testing.T) {
	var src strings.Builder
	src.WriteString("package main\n\nfunc seeded(x fake) {\n")
	for _, m := range effectBannedMethods {
		fmt.Fprintf(&src, "\t_ = x.%s\n", m)
	}
	for _, f := range effectBannedFuncs {
		fmt.Fprintf(&src, "\t%s()\n", f)
	}
	src.WriteString("}\n")
	allowedUses := 0
	for _, fn := range slices.Sorted(maps.Keys(effectLintAllowed)) {
		decl := "func " + fn + "() {\n"
		if recv, name, ok := strings.Cut(fn, "."); ok {
			decl = "func (l *" + recv + ") " + name + "() {\n"
		}
		src.WriteString(decl)
		for _, banned := range effectLintAllowed[fn] {
			fmt.Fprintf(&src, "\t_ = x.%s\n", banned)
			allowedUses++
		}
		src.WriteString("}\n")
	}
	banned := len(effectBannedMethods) + len(effectBannedFuncs)

	got := lintEffectSource(t, "reconcile_effect_seeded.go", src.String())
	for _, name := range slices.Concat(effectBannedMethods, effectBannedFuncs) {
		if !slices.ContainsFunc(got, func(f string) bool { return strings.HasSuffix(f, ": "+name) }) {
			t.Errorf("the seeded %s is not reported", name)
		}
	}
	if len(got) != banned+allowedUses {
		t.Errorf("an effect file: %d findings, want %d (the allowlist applies to step files only)", len(got), banned+allowedUses)
	}
	if got := lintEffectSource(t, "reconcile_steps_seeded.go", src.String()); len(got) != banned {
		t.Errorf("a step file: %d findings, want every banned name outside the allowlisted functions only", len(got))
	}
	for _, f := range effectLintFiles(t) {
		for _, finding := range lintEffectSource(t, f, nil) {
			t.Errorf("blind write in an effect or step: %s", finding)
		}
	}
}

// effectLintSessionReads are the session.Store methods that write nothing,
// or (UpdateRowFenced) write only through a resolved conditional writer.
var effectLintSessionReads = []string{
	"Backed", "CircuitResetGeneration", "CircuitState", "CurrentClaimBeadID", "ExtmsgHandleSource", "Get",
	"GetLocalString", "GetPersistedResponse", "GetState", "GetWait", "HasOpenSessionNamed", "LatestEphemeralTerminalFailure", "List", "ListAddresses",
	"ListAll", "ListAllForReconcile", "ListAllForReconcileWithFingerprint", "ListAllWithResponses",
	"ListByMetadataInfos", "ListLabeledSessionInfosUnfiltered", "ListStartupHealthEpisodes", "ListWaits",
	"LoadStartupHealthEpisode", "LookupConfiguredNamed", "MailboxAddress", "MailboxAddresses", "PersistedMarkers",
	"ResolveAddress", "ResolveID", "ResolveIDAllowClosed", "ResolveIDByExactID", "ResolveMailboxAddress", "Store",
	"WaitNudgeIDs", "WaitsForSession", "Holds", "ResumeHeldRefusal",
	"UpdateRowFenced",
}

// Kills a session.Store writer dropped from the lint, or added to
// session.Store later and never classified: every exported method is
// either banned or a classified read.
func TestEffectLintClassifiesEverySessionStoreMethod(t *testing.T) {
	typ := reflect.TypeOf(&session.Store{})
	for i := range typ.NumMethod() {
		name := typ.Method(i).Name
		banned, read := slices.Contains(effectBannedMethods, name), slices.Contains(effectLintSessionReads, name)
		if banned == read {
			t.Errorf("session.Store.%s: banned=%v read=%v; classify it exactly once", name, banned, read)
		}
	}
}

// Kills a lint that misses a raw provider call, an allowlist that leaks
// past its function or its verbs, and a raw provider call in an effect or
// step: a generated fixture calls every verb from a plain function and each
// allowlisted function's verbs from that function, alongside a timer Stop
// and a Start field, which are not provider calls.
func TestEffectLintBansRawProviderCalls(t *testing.T) {
	var src strings.Builder
	src.WriteString("package main\n\nfunc seeded(sp provider) {\n\t_ = p.last.Start\n\tt.Stop()\n")
	for _, v := range effectProviderVerbs {
		fmt.Fprintf(&src, "\t_ = sp.%s(name)\n", v)
	}
	src.WriteString("}\n")
	leaks := 0
	for _, fn := range slices.Sorted(maps.Keys(effectProviderAllowed)) {
		decl := "func " + fn + "() {\n"
		if recv, name, ok := strings.Cut(fn, "."); ok {
			decl = "func (e " + recv + ") " + name + "() {\n"
		}
		src.WriteString(decl)
		for _, v := range effectProviderVerbs { // the allowlisted verbs pass, the rest leak
			fmt.Fprintf(&src, "\t_ = leaf.%s(name)\n", v)
			if !slices.Contains(effectProviderAllowed[fn], v) {
				leaks++
			}
		}
		src.WriteString("}\n")
	}
	for _, path := range []string{"reconcile_effect_seeded.go", "reconcile_steps_seeded.go"} {
		got := lintEffectSource(t, path, src.String())
		for _, v := range effectProviderVerbs {
			if !slices.ContainsFunc(got, func(f string) bool { return strings.HasSuffix(f, ": provider "+v) }) {
				t.Errorf("%s: the seeded raw %s is not reported", path, v)
			}
		}
		if want := len(effectProviderVerbs) + leaks; len(got) != want {
			t.Errorf("%s: %d findings %q, want %d (each verb once outside the allowlist, and each verb an allowlisted function is not allowed)", path, len(got), got, want)
		}
	}
	// STALE-READ M4: any Kill* method is a verb, a package's Kill* function
	// is none, and the session fence, where the destructive calls live, is
	// linted.
	kills := "package main\n\nimport \"github.com/gastownhall/gascity/internal/session\"\n\nfunc seeded(sp provider) {\n\t_ = sp.KillTheNextThing(name)\n\t_ = session.KillPendingPatch(now)\n}\n"
	if got := lintEffectSource(t, "reconcile_effect_seeded.go", kills); len(got) != 1 || !strings.HasSuffix(got[0], ": provider KillTheNextThing") {
		t.Errorf("Kill* findings %q, want the method alone", got)
	}
	if !slices.Contains(effectLintFiles(t), "reconcile_session_fence.go") {
		t.Error("the session fence is not linted")
	}
}

// Kills an effect or step that assembles its own mechanics again (the
// conformance review's delta 8): each lock helper, runTx and fencedWriter
// verb, named in an effect or step file, is reported, and passes only in the
// transaction or the allowlisted function.
func TestEffectLintBansMechanicsOutsideTheTransaction(t *testing.T) {
	var src strings.Builder
	src.WriteString("package main\n\nfunc seeded(x fake) {\n")
	for _, m := range effectTxOnly {
		fmt.Fprintf(&src, "\t_ = x.%s\n\t%s()\n", m, m)
	}
	src.WriteString("}\n\nfunc clearSessionWaitHoldFenced(x fake) {\n\t_ = x.updateMetadataFenced\n}\n")
	for _, path := range []string{"reconcile_effect_seeded.go", "reconcile_steps_seeded.go"} {
		got := lintEffectSource(t, path, src.String())
		for _, m := range effectTxOnly {
			if n := len(slices.DeleteFunc(slices.Clone(got), func(f string) bool { return !strings.HasSuffix(f, ": mechanics "+m) })); n != 2 {
				t.Errorf("%s: %s reported %d times, want both uses in seeded and none in the allowlisted function", path, m, n)
			}
		}
	}
	if got := lintEffectSource(t, "reconcile_effect_tx.go", src.String()); slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, ": mechanics ") }) {
		t.Errorf("the transaction's own file: %v, want its mechanics allowed", got)
	}
	// A Probe or Call holding a store resolves no writer of its own (review N7).
	const writer = "package main\n\nfunc probe(s store) {\n\tw, _, _ := beads.ResolveConditionalWriter(s)\n\t_ = w.UpdateIfMatch(\"id\", 1, opts)\n}\n"
	if got := lintEffectSource(t, "reconcile_effect_seeded.go", writer); len(got) != 2 {
		t.Errorf("a conditional writer resolved in an effect file: %v, want both uses reported", got)
	}
}

// The seal (EFFECT-STRUCTURE §2.2) is v2purity's typed rule, checked on
// every compile through nogo (tools/nogo/analyzers/v2purity): a value of a
// proof type is built, or a field of one written, only in its minting file.
// Each one's zero value proves nothing, which this test holds.

// Kills a sealed type whose zero value proves something, which a value
// minted by declaration alone would then forge: the zero runtime read
// proves nothing (Unsupported), the zero legs read none and hold, the zero
// work read counts as work, the zero verdict holds, and the zero census
// closes nothing.
func TestSealedZeroValuesProveNothing(t *testing.T) {
	var rt txRuntime
	if rt.Class != rtUnsupported || rt.Alive() {
		t.Errorf("zero txRuntime: class %d alive %t, want unsupported", rt.Class, rt.Alive())
	}
	if v := fenceDestructive(&rt, txFence{}, fenceRequest{Row: fenceRow("a", "tok-a"), Legs: legAttach}); v.Proceed {
		t.Errorf("zero reads: %+v, want held", v)
	}
	if v := fenceDestructive(&txRuntime{Class: rtAlive, Same: true}, txFence{Work: &txWork{}}, fenceRequest{Row: fenceRow("a", "tok-a"), Legs: legAttach | legWork}); v.Proceed {
		t.Errorf("zero legs and work: %+v, want held", v)
	}
	if v, confirmed := stopFenced(context.Background(), nil, fenceVerdict{}, nil, time.Now); v.Proceed || confirmed {
		t.Errorf("zero verdict: %+v confirmed %t, want held", v, confirmed)
	}
	if (completeCensus{}).Closed(rowKey{Leg: "sessions", ID: "gc-1"}) {
		t.Error("zero census closed a row")
	}
	if (finalizeWork{}).free {
		t.Error("zero finalizeWork proved the seat free")
	}
}
