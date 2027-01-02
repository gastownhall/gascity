// Package providerledger owns the checked inventory that connects provider
// construction paths to their required contract dispositions.
package providerledger

import (
	"errors"
	"fmt"
	pathpkg "path"
	"sort"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/testpolicy/waiverclock"
)

const moduleImportPath = "github.com/gastownhall/gascity"

// SymbolRef identifies a Go declaration by import path and declared name.
type SymbolRef struct {
	ImportPath string
	Name       string
}

// Role classifies how an entry is used.
type Role string

const (
	// RoleProductionProvider marks a provider reachable from production wiring.
	RoleProductionProvider Role = "production_provider"
	// RoleReusableDouble marks a provider deliberately reused by tests.
	RoleReusableDouble Role = "reusable_double"
)

// Port identifies the interface contract implemented by a ledger entry.
type Port string

const (
	// PortRuntimeProvider is the runtime.Provider interface.
	PortRuntimeProvider Port = "runtime.Provider"
)

// ContractID identifies one executable conformance contract.
type ContractID string

const (
	// ContractRuntimeProvider is the full runtimetest provider contract.
	ContractRuntimeProvider ContractID = "runtime.Provider"
)

// Disposition records how one required contract is accounted for.
type Disposition string

const (
	// DispositionProved records an executable, source-checked contract proof.
	DispositionProved Disposition = "proved"
	// DispositionWaived records a temporary, owned contract gap.
	DispositionWaived Disposition = "waived"
	// DispositionNotApplicable records why a contract does not apply.
	DispositionNotApplicable Disposition = "not_applicable"
)

var (
	runtimeProviderRunner            = repoSymbol("internal/runtime/runtimetest", "RunProviderTests")
	runtimeProviderRunnerWithOptions = repoSymbol("internal/runtime/runtimetest", "RunProviderTestsWithOptions")
	runtimetestOptionsType           = repoSymbol("internal/runtime/runtimetest", "Options")
)

const (
	// RuntimeBuiltinCatalog names cmd/gc's static runtime provider registry.
	RuntimeBuiltinCatalog = "runtime.builtin"
	// runtimeDoubleBoundaryPath is the designated runtime.Provider double source.
	runtimeDoubleBoundaryPath = "internal/runtime/fake.go"
	// runtimeContractWaiverOwner owns the remaining production-runtime gaps.
	// It is pinned by TestRuntimeWaiverOwnerIsPinnedAndWellFormed: changing it
	// re-owns every runtime waiver at once, so it needs to be a deliberate edit.
	runtimeContractWaiverOwner = "ga-80po0c.3"

	// MarkdownStart begins the generated TESTING.md table.
	MarkdownStart = "<!-- BEGIN CHECKED RUNTIME PROVIDER LEDGER -->"
	// MarkdownEnd ends the generated TESTING.md table.
	MarkdownEnd = "<!-- END CHECKED RUNTIME PROVIDER LEDGER -->"

	maxWaiverHorizon = 90 * 24 * time.Hour
)

// CatalogRef binds a ledger entry to a discoverable production catalog key.
type CatalogRef struct {
	Name string
	Key  string
}

// SourceRef binds a composition outside a catalog to its production source.
type SourceRef struct {
	File     string
	Function string
	Reason   string
}

// ProofRef binds an exact runnable test to its contract runner. AllowedCalls
// lists pure setup calls permitted inside the inline provider factory; provider
// construction itself is always bound separately through ContractClaim.
type ProofRef struct {
	File         string
	Test         string
	Runner       SymbolRef
	AllowedCalls []SymbolRef

	// Options, when non-nil, requires the contract runner call to pass a
	// third argument: a runtimetest.Options{...} composite literal whose
	// fields match exactly, and requires Runner to be
	// runtimeProviderRunnerWithOptions instead of runtimeProviderRunner.
	Options *ProofOptions

	// Scope optionally narrows what a proved claim establishes when a
	// source-bound constructor is proved on one execution path but not its
	// whole surface. It is rendered alongside the proved status so the ledger
	// does not overstate coverage — for example a router composition proved on
	// its default route while its alternate route is covered by focused tests.
	Scope string
}

// ProofOptions restricts which runtimetest.Options fields a proof may set on
// the contract runner call to literal values the AST proof validator can
// check statically. SkipStartError is deliberately excluded: a func value
// can't be verified statically, so allowing it here could let a proved claim
// hide a skip behind it.
type ProofOptions struct {
	DuplicateStartReconnects bool
	// NudgeUnsupported marks a provider with no input channel, whose proof
	// holds its nudges to runtime.ErrNudgeUnsupported instead of a delivery.
	NudgeUnsupported bool
}

// Waiver is a temporary, owned exception to an applicable contract.
type Waiver struct {
	Owner   string
	Expires time.Time
	Reason  string
}

// ContractClaim accounts for one contract through exactly one disposition.
type ContractClaim struct {
	Constructor         SymbolRef
	Contract            ContractID
	Disposition         Disposition
	Proof               *ProofRef
	Waiver              *Waiver
	NotApplicableReason string
}

// Entry connects one provider construction path to its required contracts.
type Entry struct {
	ID             string
	Roles          []Role
	Port           Port
	Constructors   []SymbolRef
	DoubleType     *SymbolRef
	DoubleBoundary string

	// Production providers have exactly one catalog or source binding.
	Catalog *CatalogRef
	Source  *SourceRef

	Claims []ContractClaim
}

// Catalog returns fresh entries from the checked runtime-provider ledger.
func Catalog() []Entry {
	autoConstructor := repoSymbol("internal/runtime/auto", "New")
	guardConstructor := repoSymbol("internal/runtime/guard", "New")
	hybridConstructor := repoSymbol("internal/runtime/hybrid", "New")
	return []Entry{
		reusableBuiltin(
			"fake", "exact:fake", repoSymbol("internal/runtime", "Fake"),
			provedRuntime(
				repoSymbol("internal/runtime", "NewFake"),
				"internal/runtime/fake_conformance_test.go",
				"TestFakeConformance",
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			),
		),
		reusableBuiltin(
			"fail", "exact:fail", repoSymbol("internal/runtime", "Fake"),
			notApplicableRuntime(
				repoSymbol("internal/runtime", "NewFailFake"),
				"intentional faulting double: a successful lifecycle cannot be exercised, so the successful-provider contract is not applicable",
			),
		),
		builtin(
			"subprocess", "exact:subprocess", nil,
			provedRuntimeWithOptions(
				repoSymbol("internal/runtime/subprocess", "NewSeamBacked"),
				"internal/runtime/subprocess/seam_conformance_test.go",
				"TestSubprocessDefaultDirSeamConformance",
				ProofOptions{NudgeUnsupported: true},
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				SymbolRef{ImportPath: "os", Name: "Getpid"},
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			),
			provedRuntimeWithOptions(
				repoSymbol("internal/runtime/subprocess", "NewSeamBackedWithDir"),
				"internal/runtime/subprocess/seam_conformance_test.go",
				"TestSubprocessSeamConformance",
				ProofOptions{NudgeUnsupported: true},
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				repoSymbol("internal/testutil", "ShortTempDir"),
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			),
		),
		builtin(
			"acp", "exact:acp", nil,
			waivedRuntime(
				repoSymbol("internal/runtime/acp", "NewSeamBacked"),
				time.Date(2027, time.February, 3, 0, 0, 0, 0, time.UTC),
				"TestACPDefaultDirConformance (internal/runtime/acp/conformance_test.go) calls "+
					"NewSeamBacked directly through runtimetest.RunProviderTests with no dir injection, reusing "+
					"the fakeacp fixture; verified clean on Linux (single run, -count=3 repeated, -race, and two "+
					"concurrent OS-process runs against the shared default euid-scoped directory). The one "+
					"remaining proof capability is a clean Darwin-lane run: ga-csh74h (Mac CI fleet-wide broken — "+
					"setup-gascity-macos's go-version default is stale against go.mod's `go 1.26.6` requirement, "+
					"failing mac-quality and skipping every downstream job including the packages-core shard "+
					"this test would run in) currently blocks that evidence. Promote to proved once ga-csh74h "+
					"is fixed and a clean Darwin run of TestACPDefaultDirConformance is recorded."+
					" Renewed by owner decision 2026-10-05 to unblock gc 1.5.1 validation, and again on 2026-11-07; the underlying test gap must be fixed separately."+
					" Re-dated as a backstop for the gc 1.6.0 release window because owner ga-80po0c.3 had not renewed it.",
			),
			provedRuntime(
				repoSymbol("internal/runtime/acp", "NewSeamBackedWithDir"),
				"internal/runtime/acp/conformance_test.go",
				"TestACPConformance",
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				repoSymbol("internal/runtime/acp", "acpConformanceCommand"),
				repoSymbol("internal/runtime/acp", "acpConformanceDir"),
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			),
		),
		builtin(
			"t3bridge", "exact:t3bridge", nil,
			provedRuntimeWithOptions(
				repoSymbol("internal/runtime/t3bridge", "NewSeamBacked"),
				"internal/runtime/t3bridge/conformance_test.go",
				"TestT3Bridge_RunProviderConformance",
				ProofOptions{DuplicateStartReconnects: true},
				repoSymbol("internal/runtime/t3bridge", "t3BridgeConformanceConfig"),
				repoSymbol("internal/runtime/t3bridge", "t3BridgeConformanceNextSessionName"),
				repoSymbol("internal/runtime/t3bridge", "t3BridgeConformanceCurrentSessionName"),
			),
		),
		builtin(
			"k8s", "exact:k8s", nil,
			waivedRuntime(
				repoSymbol("cmd/gc", "k8sProviderFromSession"),
				time.Date(2027, time.January, 29, 0, 0, 0, 0, time.UTC),
				"no runnable harness proves k8sProviderFromSession() against a live Kubernetes API plus pod exec lifecycle; focused secret-projection tests use fake K8s ops, and no kind/integration-tagged harness exists in internal/runtime/k8s."+
					" Renewed by owner decision 2026-11-07; the underlying test gap must be fixed separately. Re-dated as a backstop under ga-a9my3dm9 because owner ga-80po0c.3 had not renewed it.",
			),
		),
		builtin(
			"herdr", "exact:herdr", nil,
			waivedRuntime(
				repoSymbol("internal/runtime/herdr", "New"),
				time.Date(2027, time.February, 13, 0, 0, 0, 0, time.UTC),
				"the full conformance run is an opt-in live journey (make test-herdr-live, or GC_FAST_UNIT=0) and skips in the unit lane, in short mode, and when the herdr executable is absent."+
					" Re-dated as a backstop for the gc 1.6.0 release window because owner ga-80po0c.3 had not renewed it.",
			),
		),
		builtin(
			"hybrid", "exact:hybrid", nil,
			waivedRuntime(
				repoSymbol("cmd/gc", "newHybridProvider"),
				time.Date(2027, time.February, 8, 0, 0, 0, 0, time.UTC),
				"cmd/gc.newHybridProvider is the selected registry construction boundary. It builds the K8s backend before it consults its routing predicate, so the shared runtime contract cannot run against the wrapper without a Kubernetes client configuration."+
					" Its tmux and K8s constructors are not claimed here; internal/runtime/hybrid.New is proved separately by runtime.composition.hybrid, and the wrapper's own conditional construction stays ungated."+
					" Renewed by owner decision 2026-10-05 to unblock gc 1.5.1 validation, and again on 2026-11-07; the underlying test gap must be fixed separately."+
					" Re-dated as a backstop for the gc 1.6.0 release window because owner ga-80po0c.3 had not renewed it.",
			),
		),
		builtin(
			"exec", "prefix:exec:", nil,
			provedRuntime(
				repoSymbol("internal/runtime/exec", "NewSeamBackedForCity"),
				"internal/runtime/exec/exec_test.go",
				"TestExecConformance",
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				repoSymbol("internal/runtime/exec", "execConformanceScript"),
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			),
			provedRuntimeWithOptions(
				repoSymbol("internal/runtime/t3bridge", "NewSeamBacked"),
				"internal/runtime/t3bridge/conformance_test.go",
				"TestT3Bridge_RunProviderConformance",
				ProofOptions{DuplicateStartReconnects: true},
				repoSymbol("internal/runtime/t3bridge", "t3BridgeConformanceConfig"),
				repoSymbol("internal/runtime/t3bridge", "t3BridgeConformanceNextSessionName"),
				repoSymbol("internal/runtime/t3bridge", "t3BridgeConformanceCurrentSessionName"),
			),
		),
		builtin(
			"ssh", "prefix:ssh:", nil,
			provedRuntimeScoped(
				repoSymbol("internal/runtime/ssh", "NewSeamBacked"),
				"internal/runtime/ssh/conformance_integration_test.go",
				"TestSSHConformance",
				"hermetic ssh-client boundary; real-client transport behavior (exit-255 collapse, BatchMode/known_hosts, interactive attach) not covered",
				repoSymbol("internal/runtime/ssh", "sshConformanceEndpoint"),
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			),
		),
		builtin(
			"tmux", "exact:tmux", nil,
			provedRuntime(
				repoSymbol("internal/runtime/tmux", "NewSeamBackedWithConfig"),
				"internal/runtime/tmux/adapter_test.go",
				"TestTmuxConformance",
				repoSymbol("internal/runtime/tmux", "tmuxConformanceConfig"),
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			),
		),
		{
			ID:           "runtime.worker-site.guard",
			Roles:        []Role{RoleProductionProvider},
			Port:         PortRuntimeProvider,
			Constructors: []SymbolRef{guardConstructor},
			Source: &SourceRef{
				File:     "cmd/gc/providers.go",
				Function: "resolveWorkerSpec",
				Reason:   "a worker site's control-plane descriptor selects the guard, outside the runtime registry",
			},
			Claims: []ContractClaim{notApplicableRuntime(
				guardConstructor,
				"worker-site guard: it refuses every runtime operation, so the successful-provider contract is not applicable",
			)},
		},
		{
			ID:           "runtime.composition.auto",
			Roles:        []Role{RoleProductionProvider},
			Port:         PortRuntimeProvider,
			Constructors: []SymbolRef{autoConstructor},
			Source: &SourceRef{
				File:     "cmd/gc/providers.go",
				Function: "resolveSessionTransportProvider",
				Reason:   "conditional transport composition is outside the runtime registry",
			},
			Claims: []ContractClaim{provedRuntimeScoped(
				autoConstructor,
				"internal/runtime/auto/conformance_test.go",
				"TestAutoConformance",
				"default-route conformance; ACP route covered by focused auto routing tests",
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				repoSymbol("internal/runtime", "NewFake"),
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			)},
		},
		{
			ID:           "runtime.composition.hybrid",
			Roles:        []Role{RoleProductionProvider},
			Port:         PortRuntimeProvider,
			Constructors: []SymbolRef{hybridConstructor},
			Source: &SourceRef{
				File:     "cmd/gc/providers.go",
				Function: "newHybridProvider",
				Reason:   "conditional local/remote composition is constructed inside the wrapper, not the runtime registry",
			},
			Claims: []ContractClaim{provedRuntimeScoped(
				hybridConstructor,
				"internal/runtime/hybrid/conformance_test.go",
				"TestHybridConformance",
				"local-route conformance via RunProviderTests; remote-route delegation covered separately by internal/runtime/hybrid's fake-backed unit tests",
				SymbolRef{ImportPath: "fmt", Name: "Sprintf"},
				repoSymbol("internal/runtime", "NewFake"),
				SymbolRef{ImportPath: "sync/atomic", Name: "AddInt64"},
			)},
		},
	}
}

func repoSymbol(packagePath, name string) SymbolRef {
	return SymbolRef{ImportPath: moduleImportPath + "/" + packagePath, Name: name}
}

func runtimeCatalogRef(key string) *CatalogRef {
	return &CatalogRef{Name: RuntimeBuiltinCatalog, Key: key}
}

func builtin(id, key string, extraRoles []Role, claims ...ContractClaim) Entry {
	constructors := make([]SymbolRef, 0, len(claims))
	for _, claim := range claims {
		constructors = append(constructors, claim.Constructor)
	}
	return Entry{
		ID:           "runtime.builtin." + id,
		Roles:        append([]Role{RoleProductionProvider}, extraRoles...),
		Port:         PortRuntimeProvider,
		Constructors: normalizeSymbolRefs(constructors),
		Catalog:      runtimeCatalogRef(key),
		Claims:       append([]ContractClaim(nil), claims...),
	}
}

func reusableBuiltin(id, key string, doubleType SymbolRef, claims ...ContractClaim) Entry {
	entry := builtin(id, key, []Role{RoleReusableDouble}, claims...)
	entry.DoubleType = &doubleType
	entry.DoubleBoundary = runtimeDoubleBoundaryPath
	return entry
}

func provedRuntime(constructor SymbolRef, file, test string, allowedCalls ...SymbolRef) ContractClaim {
	return ContractClaim{
		Constructor: constructor,
		Contract:    ContractRuntimeProvider,
		Disposition: DispositionProved,
		Proof: &ProofRef{
			File:         file,
			Test:         test,
			Runner:       runtimeProviderRunner,
			AllowedCalls: append([]SymbolRef(nil), allowedCalls...),
		},
	}
}

func provedRuntimeScoped(constructor SymbolRef, file, test, scope string, allowedCalls ...SymbolRef) ContractClaim {
	claim := provedRuntime(constructor, file, test, allowedCalls...)
	claim.Proof.Scope = scope
	return claim
}

// provedRuntimeWithOptions builds a proved claim whose contract runner call
// passes a runtimetest.Options{...} literal as a third argument, restricted
// to the fields opts declares.
func provedRuntimeWithOptions(constructor SymbolRef, file, test string, opts ProofOptions, allowedCalls ...SymbolRef) ContractClaim {
	return ContractClaim{
		Constructor: constructor,
		Contract:    ContractRuntimeProvider,
		Disposition: DispositionProved,
		Proof: &ProofRef{
			File:         file,
			Test:         test,
			Runner:       runtimeProviderRunnerWithOptions,
			AllowedCalls: append([]SymbolRef(nil), allowedCalls...),
			Options:      &opts,
		},
	}
}

// waivedRuntime builds a claim that defers proof of the runtime.Provider
// contract to a dated waiver. Each call site supplies its own expires
// literal rather than a shared expiry: a single shared expiry previously
// caused every remaining waiver to lapse in lockstep and turn the whole
// ledger check red at once (GitHub #5195), which was "fixed" by pushing
// the one shared date forward instead of dating each gap independently.
//
// Prefer a short horizon (weeks, not the 90-day maxWaiverHorizon the
// validator allows): a long horizon hides a stalled contract behind a
// green run, while a short one puts the question back in front of the
// owner while the context is still fresh.
func waivedRuntime(constructor SymbolRef, expires time.Time, reason string) ContractClaim {
	return ContractClaim{
		Constructor: constructor,
		Contract:    ContractRuntimeProvider,
		Disposition: DispositionWaived,
		Waiver: &Waiver{
			Owner:   runtimeContractWaiverOwner,
			Expires: expires,
			Reason:  reason,
		},
	}
}

func notApplicableRuntime(constructor SymbolRef, reason string) ContractClaim {
	return ContractClaim{
		Constructor:         constructor,
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: reason,
	}
}

// Validate checks ledger structure. It never reads or takes a clock: whether a
// waiver's date is acceptable today is a separate question, answered by handing
// Expiries to internal/testpolicy/waiverclock from the one never-cached date
// check (internal/testpolicy/waiverexpiry). Keeping the two apart is what lets
// this check's result be cached without going stale on the calendar.
func Validate(entries []Entry) error {
	var problems []string
	seenIDs := make(map[string]bool)
	seenCatalogKeys := make(map[string]string)
	seenSourceRefs := make(map[string]string)

	for _, entry := range entries {
		prefix := fmt.Sprintf("entry %q", entry.ID)
		if strings.TrimSpace(entry.ID) == "" {
			problems = append(problems, "entry ID is required")
		}
		if seenIDs[entry.ID] {
			problems = append(problems, prefix+" is duplicated")
		}
		seenIDs[entry.ID] = true
		if len(entry.Constructors) == 0 {
			problems = append(problems, prefix+" requires at least one constructor symbol")
		}
		seenConstructors := make(map[SymbolRef]bool)
		for _, constructor := range entry.Constructors {
			if err := validateSymbolRef(constructor); err != nil {
				problems = append(problems, fmt.Sprintf("%s constructor: %v", prefix, err))
			}
			if seenConstructors[constructor] {
				problems = append(problems, fmt.Sprintf("%s repeats constructor %s", prefix, renderSymbolRef(constructor)))
			}
			seenConstructors[constructor] = true
		}

		roles := make(map[Role]bool)
		for _, role := range entry.Roles {
			switch role {
			case RoleProductionProvider, RoleReusableDouble:
			default:
				problems = append(problems, fmt.Sprintf("%s has unknown role %q", prefix, role))
			}
			if roles[role] {
				problems = append(problems, fmt.Sprintf("%s repeats role %q", prefix, role))
			}
			roles[role] = true
		}
		if len(roles) == 0 {
			problems = append(problems, prefix+" requires at least one role")
		}
		switch {
		case roles[RoleReusableDouble]:
			if entry.DoubleType == nil {
				problems = append(problems, prefix+" reusable_double role requires a double type")
			} else if err := validateSymbolRef(*entry.DoubleType); err != nil {
				problems = append(problems, fmt.Sprintf("%s double type: %v", prefix, err))
			}
			boundary := pathpkg.Clean(strings.TrimSpace(entry.DoubleBoundary))
			if boundary == "." || strings.HasPrefix(boundary, "../") || strings.HasPrefix(boundary, "/") {
				problems = append(problems, prefix+" reusable_double role requires a repository-relative double boundary")
			}
		case entry.DoubleType != nil:
			problems = append(problems, prefix+" double type requires role reusable_double")
		case strings.TrimSpace(entry.DoubleBoundary) != "":
			problems = append(problems, prefix+" double boundary requires role reusable_double")
		}
		if (entry.Catalog != nil || entry.Source != nil) && !roles[RoleProductionProvider] {
			problems = append(problems, prefix+" discovery binding requires role production_provider")
		}
		if roles[RoleProductionProvider] {
			discoveryCount := 0
			if entry.Catalog != nil {
				discoveryCount++
			}
			if entry.Source != nil {
				discoveryCount++
			}
			if discoveryCount != 1 {
				problems = append(problems, prefix+" production provider requires exactly one catalog or source binding")
			}
		}
		if entry.Catalog != nil {
			catalogKey := entry.Catalog.Name + "/" + entry.Catalog.Key
			if strings.TrimSpace(entry.Catalog.Name) == "" || strings.TrimSpace(entry.Catalog.Key) == "" {
				problems = append(problems, prefix+" catalog name and key are required")
			} else if entry.Catalog.Name != RuntimeBuiltinCatalog {
				problems = append(problems, fmt.Sprintf("%s has unknown catalog %q", prefix, entry.Catalog.Name))
			} else if prior := seenCatalogKeys[catalogKey]; prior != "" {
				problems = append(problems, fmt.Sprintf("%s catalog key %s is also owned by %q", prefix, catalogKey, prior))
			} else {
				seenCatalogKeys[catalogKey] = entry.ID
			}
		}
		if entry.Source != nil {
			if strings.TrimSpace(entry.Source.File) == "" || strings.TrimSpace(entry.Source.Function) == "" || strings.TrimSpace(entry.Source.Reason) == "" {
				problems = append(problems, prefix+" source file, function, and reason are required")
			} else {
				sourceFile := pathpkg.Clean(strings.ReplaceAll(strings.TrimSpace(entry.Source.File), "\\", "/"))
				sourceKey := sourceFile + "#" + strings.TrimSpace(entry.Source.Function)
				if prior := seenSourceRefs[sourceKey]; prior != "" {
					problems = append(problems, fmt.Sprintf("%s source binding %s is also owned by %q", prefix, sourceKey, prior))
				} else {
					seenSourceRefs[sourceKey] = entry.ID
				}
			}
		}

		if entry.Port != PortRuntimeProvider {
			problems = append(problems, fmt.Sprintf("%s has unknown port %q", prefix, entry.Port))
		}
		type claimKey struct {
			constructor SymbolRef
			contract    ContractID
		}
		seenClaims := make(map[claimKey]bool)
		for _, claim := range entry.Claims {
			claimPrefix := claimLabel(entry, claim)
			if err := validateSymbolRef(claim.Constructor); err != nil {
				problems = append(problems, fmt.Sprintf("%s claim constructor: %v", prefix, err))
			} else if !seenConstructors[claim.Constructor] {
				problems = append(problems, fmt.Sprintf("%s constructor %s is not declared by the entry", prefix, renderSymbolRef(claim.Constructor)))
			}
			if claim.Contract != ContractRuntimeProvider {
				problems = append(problems, fmt.Sprintf("%s is not required by port %s", claimPrefix, entry.Port))
			}
			key := claimKey{constructor: claim.Constructor, contract: claim.Contract}
			if seenClaims[key] {
				problems = append(problems, claimPrefix+" is duplicated")
			}
			seenClaims[key] = true
			problems = append(problems, validateClaim(claimPrefix, claim)...)
		}
		for _, constructor := range entry.Constructors {
			if !seenClaims[claimKey{constructor: constructor, contract: ContractRuntimeProvider}] {
				problems = append(problems, fmt.Sprintf("%s constructor %s is missing required contract %s", prefix, renderSymbolRef(constructor), ContractRuntimeProvider))
			}
		}
	}

	return joinProblems(problems)
}

// Expiries returns one dated expiry per waived claim, for the waiver clock to
// judge against today. A waiver with no owner or no date is left out: Validate
// already reports it, and handing it on would turn one authoring mistake into
// two findings.
func Expiries(entries []Entry) []waiverclock.Expiry {
	var expiries []waiverclock.Expiry
	for _, entry := range entries {
		for _, claim := range entry.Claims {
			waiver := claim.Waiver
			if waiver == nil || waiver.Expires.IsZero() || strings.TrimSpace(waiver.Owner) == "" {
				continue
			}
			expiries = append(expiries, waiverclock.Expiry{
				Label:   claimLabel(entry, claim),
				Owner:   waiver.Owner,
				Expires: waiver.Expires,
				Horizon: maxWaiverHorizon,
			})
		}
	}
	return expiries
}

func claimLabel(entry Entry, claim ContractClaim) string {
	return fmt.Sprintf("entry %q constructor %s contract %s", entry.ID, renderSymbolRef(claim.Constructor), claim.Contract)
}

func hasRole(roles []Role, want Role) bool {
	for _, role := range roles {
		if role == want {
			return true
		}
	}
	return false
}

// validateClaim reports the claim's structural problems. It deliberately does
// not judge the waiver's date; see Expiries.
func validateClaim(prefix string, claim ContractClaim) (problems []string) {
	payloads := 0
	if claim.Proof != nil {
		payloads++
	}
	if claim.Waiver != nil {
		payloads++
	}
	if strings.TrimSpace(claim.NotApplicableReason) != "" {
		payloads++
	}
	if payloads != 1 {
		problems = append(problems, prefix+" requires exactly one of proof, waiver, or not-applicable reason")
	}

	switch claim.Disposition {
	case DispositionProved:
		if claim.Proof == nil {
			problems = append(problems, prefix+" proved claim requires a proof")
		} else {
			if strings.TrimSpace(claim.Proof.File) == "" || strings.TrimSpace(claim.Proof.Test) == "" {
				problems = append(problems, prefix+" proof file and test are required")
			}
			if err := validateSymbolRef(claim.Proof.Runner); err != nil {
				problems = append(problems, fmt.Sprintf("%s proof runner: %v", prefix, err))
			} else if claim.Contract == ContractRuntimeProvider {
				wantRunner := runtimeProviderRunner
				if claim.Proof.Options != nil {
					wantRunner = runtimeProviderRunnerWithOptions
				}
				if claim.Proof.Runner != wantRunner {
					problems = append(problems, fmt.Sprintf("%s proof runner is %s, want %s", prefix, renderSymbolRef(claim.Proof.Runner), renderSymbolRef(wantRunner)))
				}
			}
			seenAllowed := make(map[SymbolRef]bool)
			for _, allowed := range claim.Proof.AllowedCalls {
				if err := validateSymbolRef(allowed); err != nil {
					problems = append(problems, fmt.Sprintf("%s allowed proof call: %v", prefix, err))
				}
				if seenAllowed[allowed] {
					problems = append(problems, fmt.Sprintf("%s repeats allowed proof call %s", prefix, renderSymbolRef(allowed)))
				}
				seenAllowed[allowed] = true
			}
		}
	case DispositionWaived:
		if claim.Waiver == nil {
			problems = append(problems, prefix+" waived claim requires a waiver")
		}
	case DispositionNotApplicable:
		if strings.TrimSpace(claim.NotApplicableReason) == "" {
			problems = append(problems, prefix+" not-applicable claim requires a reason")
		}
	default:
		problems = append(problems, fmt.Sprintf("%s has unknown disposition %q", prefix, claim.Disposition))
	}

	if waiver := claim.Waiver; waiver != nil {
		if strings.TrimSpace(waiver.Owner) == "" {
			problems = append(problems, prefix+" waiver owner is required")
		}
		if strings.TrimSpace(waiver.Reason) == "" {
			problems = append(problems, prefix+" waiver reason is required")
		}
		if waiver.Expires.IsZero() {
			problems = append(problems, prefix+" waiver expiry is required")
		}
	}
	return problems
}

func validateSymbolRef(ref SymbolRef) error {
	if strings.TrimSpace(ref.ImportPath) == "" || strings.TrimSpace(ref.Name) == "" {
		return errors.New("import path and name are required")
	}
	return nil
}

func normalizeSymbolRefs(refs []SymbolRef) []SymbolRef {
	unique := make(map[SymbolRef]bool)
	for _, ref := range refs {
		unique[ref] = true
	}
	refs = refs[:0]
	for ref := range unique {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].ImportPath != refs[j].ImportPath {
			return refs[i].ImportPath < refs[j].ImportPath
		}
		return refs[i].Name < refs[j].Name
	})
	return refs
}

func equalSymbolRefs(left, right []SymbolRef) bool {
	left = normalizeSymbolRefs(append([]SymbolRef(nil), left...))
	right = normalizeSymbolRefs(append([]SymbolRef(nil), right...))
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func renderSymbolRef(ref SymbolRef) string {
	packagePath := strings.TrimPrefix(ref.ImportPath, moduleImportPath+"/")
	return packagePath + "." + ref.Name
}

func renderSymbolRefs(refs []SymbolRef) string {
	refs = normalizeSymbolRefs(append([]SymbolRef(nil), refs...))
	values := make([]string, len(refs))
	for i, ref := range refs {
		values[i] = renderSymbolRef(ref)
	}
	return strings.Join(values, ", ")
}

// RenderMarkdown renders the canonical marker-delimited ledger table.
func RenderMarkdown(entries []Entry) string {
	entries = append([]Entry(nil), entries...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })

	var out strings.Builder
	out.WriteString(MarkdownStart)
	out.WriteString("\n")
	out.WriteString("This table is rendered from `internal/testutil/providerledger` and checked by `bazel test //internal/testutil/providerledger:providerledger_test`; edit the Go ledger, then regenerate this block from the repository root with `GC_TEST_REPO_ROOT=\"$PWD\" bazel run //internal/testutil/providerledger:providerledger_test -- -test.run='^TestCatalogMatchesProductionWiringAndDocumentation$' -update` (or paste the expected block printed on drift).\n\n")
	out.WriteString("| Provider path | Roles | Reusable type | Port | Constructor | Discovery | Contract | Status |\n")
	out.WriteString("|---|---|---|---|---|---|---|---|\n")
	for _, entry := range entries {
		claims := append([]ContractClaim(nil), entry.Claims...)
		sort.Slice(claims, func(i, j int) bool {
			if claims[i].Constructor != claims[j].Constructor {
				return symbolRefLess(claims[i].Constructor, claims[j].Constructor)
			}
			return claims[i].Contract < claims[j].Contract
		})
		for _, claim := range claims {
			fmt.Fprintf(&out, "| `%s` | %s | %s | `%s` | `%s` | %s | `%s` | %s |\n",
				markdownCell(entry.ID),
				markdownCell(renderRoles(entry.Roles)),
				renderDoubleType(entry),
				markdownCell(string(entry.Port)),
				markdownCell(renderSymbolRef(claim.Constructor)),
				markdownCell(renderDiscovery(entry)),
				markdownCell(string(claim.Contract)),
				markdownCell(renderClaim(claim)),
			)
		}
	}
	out.WriteString(MarkdownEnd)
	return out.String()
}

func renderDoubleType(entry Entry) string {
	if entry.DoubleType == nil {
		return "—"
	}
	return "`" + markdownCell(renderSymbolRef(*entry.DoubleType)) + "`"
}

func symbolRefLess(left, right SymbolRef) bool {
	if left.ImportPath != right.ImportPath {
		return left.ImportPath < right.ImportPath
	}
	return left.Name < right.Name
}

func renderRoles(roles []Role) string {
	values := make([]string, len(roles))
	for i, role := range roles {
		values[i] = string(role)
	}
	sort.Strings(values)
	return strings.Join(values, ", ")
}

func renderDiscovery(entry Entry) string {
	var bindings []string
	if entry.Catalog != nil {
		bindings = append(bindings, entry.Catalog.Name+"/"+entry.Catalog.Key)
	}
	if entry.Source != nil {
		bindings = append(bindings, fmt.Sprintf("source: %s#%s — %s", entry.Source.File, entry.Source.Function, entry.Source.Reason))
	}
	if hasRole(entry.Roles, RoleReusableDouble) && strings.TrimSpace(entry.DoubleBoundary) != "" {
		bindings = append(bindings, "reusable: "+entry.DoubleBoundary)
	}
	if len(bindings) == 0 {
		return "invalid: no discovery binding"
	}
	return strings.Join(bindings, "; ")
}

func renderClaim(claim ContractClaim) string {
	switch claim.Disposition {
	case DispositionProved:
		if claim.Proof == nil {
			return "proved (invalid: no proof)"
		}
		if scope := strings.TrimSpace(claim.Proof.Scope); scope != "" {
			return fmt.Sprintf("proved by %s#%s (%s)", claim.Proof.File, claim.Proof.Test, scope)
		}
		return fmt.Sprintf("proved by %s#%s", claim.Proof.File, claim.Proof.Test)
	case DispositionWaived:
		if claim.Waiver == nil {
			return "waived (invalid: no waiver)"
		}
		return fmt.Sprintf("waived by %s through %s: %s", claim.Waiver.Owner, claim.Waiver.Expires.Format("2006-01-02"), claim.Waiver.Reason)
	case DispositionNotApplicable:
		return "not applicable: " + claim.NotApplicableReason
	default:
		return "invalid disposition: " + string(claim.Disposition)
	}
}

func markdownCell(value string) string {
	value = strings.ReplaceAll(value, "|", "\\|")
	return strings.Join(strings.Fields(value), " ")
}

// CheckMarkdown checks the single generated TESTING.md ledger block.
func CheckMarkdown(document string, entries []Entry) error {
	start, end, err := markerBlockBounds(document)
	if err != nil {
		return err
	}
	if got, want := document[start:end], RenderMarkdown(entries); got != want {
		return fmt.Errorf("TESTING.md checked runtime provider table does not match the provider ledger; replace the marker block with:\n%s", want)
	}
	return nil
}

// ReplaceMarkdownBlock swaps the marked ledger block for replacement, leaving
// the rest of the document byte-identical.
func ReplaceMarkdownBlock(document, replacement string) (string, error) {
	start, end, err := markerBlockBounds(document)
	if err != nil {
		return "", err
	}
	return document[:start] + replacement + document[end:], nil
}

// markerBlockBounds locates the single marked ledger block, returning the
// half-open byte range that covers it including both markers.
func markerBlockBounds(document string) (start, end int, err error) {
	if strings.Count(document, MarkdownStart) != 1 || strings.Count(document, MarkdownEnd) != 1 {
		return 0, 0, errors.New("TESTING.md must contain exactly one checked runtime provider ledger marker pair")
	}
	start = strings.Index(document, MarkdownStart)
	end = strings.Index(document[start:], MarkdownEnd)
	if end < 0 {
		return 0, 0, errors.New("TESTING.md checked runtime provider ledger markers are out of order")
	}
	return start, end + start + len(MarkdownEnd), nil
}

func joinProblems(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return errors.New(strings.Join(problems, "\n"))
}
