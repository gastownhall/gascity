package providerledger

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

// updateLedgerDoc regenerates the TESTING.md checked runtime provider block
// from the Go ledger when set. Run, from the repository root:
//
//	GC_TEST_REPO_ROOT="$PWD" bazel run //internal/testutil/providerledger:providerledger_test -- -test.run='^TestCatalogMatchesProductionWiringAndDocumentation$' -update
var updateLedgerDoc = flag.Bool("update", false, "regenerate the TESTING.md checked runtime provider ledger block from the Go ledger")

func TestValidateRejectsInvalidContractClaims(t *testing.T) {
	now := time.Date(2026, time.July, 13, 12, 0, 0, 0, time.UTC)
	validWaiver := &Waiver{
		Owner:   "example-owner",
		Expires: now.Add(30 * 24 * time.Hour),
		Reason:  "tracked legacy contract gap",
	}
	validProof := &ProofRef{
		File:   "internal/runtime/fake_conformance_test.go",
		Test:   "TestFakeConformance",
		Runner: runtimeProviderRunner,
	}

	tests := []struct {
		name  string
		claim ContractClaim
		want  string
	}{
		{
			name: "waived contract has no waiver",
			claim: ContractClaim{
				Contract:    ContractRuntimeProvider,
				Disposition: DispositionWaived,
			},
			want: "waived claim requires a waiver",
		},
		{
			name: "waiver also has not-applicable reason",
			claim: ContractClaim{
				Contract:            ContractRuntimeProvider,
				Disposition:         DispositionWaived,
				Waiver:              validWaiver,
				NotApplicableReason: "faulting provider",
			},
			want: "exactly one of proof, waiver, or not-applicable reason",
		},
		{
			name: "waiver has no owner",
			claim: ContractClaim{
				Contract:    ContractRuntimeProvider,
				Disposition: DispositionWaived,
				Waiver: &Waiver{
					Expires: now.Add(30 * 24 * time.Hour),
					Reason:  "owner omitted",
				},
			},
			want: "waiver owner is required",
		},
		{
			name: "not applicable has no reason",
			claim: ContractClaim{
				Contract:    ContractRuntimeProvider,
				Disposition: DispositionNotApplicable,
			},
			want: "not-applicable claim requires a reason",
		},
		{
			name: "proved contract has no proof",
			claim: ContractClaim{
				Contract:    ContractRuntimeProvider,
				Disposition: DispositionProved,
			},
			want: "proved claim requires a proof",
		},
		{
			name: "proof uses the wrong contract runner",
			claim: ContractClaim{
				Contract:    ContractRuntimeProvider,
				Disposition: DispositionProved,
				Proof: &ProofRef{
					File:   validProof.File,
					Test:   validProof.Test,
					Runner: SymbolRef{ImportPath: "example.test/contract", Name: "Run"},
				},
			},
			want: "proof runner is example.test/contract.Run, want internal/runtime/runtimetest.RunProviderTests",
		},
		{
			name: "not applicable also has waiver",
			claim: ContractClaim{
				Contract:            ContractRuntimeProvider,
				Disposition:         DispositionNotApplicable,
				Waiver:              validWaiver,
				NotApplicableReason: "faulting provider",
			},
			want: "exactly one of proof, waiver, or not-applicable reason",
		},
		{
			name: "not applicable also has proof",
			claim: ContractClaim{
				Contract:            ContractRuntimeProvider,
				Disposition:         DispositionNotApplicable,
				Proof:               validProof,
				NotApplicableReason: "faulting provider",
			},
			want: "exactly one of proof, waiver, or not-applicable reason",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := validRuntimeEntry("runtime.fixture", "exact:fixture", tt.claim)
			err := Validate([]Entry{entry})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestValidateProofRefsRequiresDirectUngatedContractFactory(t *testing.T) {
	const imports = `import (
	fmtalias "fmt"
	runtimealias "github.com/gastownhall/gascity/internal/runtime"
	contractalias "github.com/gastownhall/gascity/internal/runtime/runtimetest"
	testalias "testing"
)
`
	tests := []struct {
		name        string
		packageName string
		file        string
		body        string
		allowed     []SymbolRef
		want        string
	}{
		{
			name: "direct constructor factory",
			body: `func TestProof(t *testalias.T) {
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, "session"
	})
}`,
		},
		{
			name: "disconnected constructor",
			body: `func TestProof(t *testalias.T) {
	_ = runtimealias.NewFake()
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return nil, nil, "session"
	})
}`,
			want: "only zero-value var declarations may precede the contract runner",
		},
		{
			name: "different constructor",
			body: `func TestProof(t *testalias.T) {
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFailFake(), nil, "session"
	})
}`,
			want: "factory must return constructor internal/runtime.NewFake directly",
		},
		{
			name:        "external test package local wrapper",
			packageName: "runtime_test",
			file:        "internal/runtime/provider_test.go",
			body: `func NewFake() any { return runtimealias.NewFailFake() }
func TestProof(t *testalias.T) {
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return NewFake(), nil, "session"
	})
}`,
			want: "factory must return constructor internal/runtime.NewFake directly",
		},
		{
			name: "different runner",
			body: `func TestProof(t *testalias.T) {
	contractalias.RunLifecycleTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, "session"
	})
}`,
			want: "final statement must call contract runner internal/runtime/runtimetest.RunProviderTests",
		},
		{
			name: "missing named proof",
			body: `func TestOther(t *testalias.T) {
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, "session"
	})
}`,
			want: "proof test TestProof must appear exactly once",
		},
		{
			name: "generic test is not runnable",
			body: `func TestProof[T any](t *testalias.T) {
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, "session"
	})
}`,
			want: "must not declare type parameters",
		},
		{
			name: "pre-run helper gate",
			body: `func TestProof(t *testalias.T) {
	requireProvider(t)
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, "session"
	})
}`,
			want: "only zero-value var declarations may precede the contract runner",
		},
		{
			name: "direct skip",
			body: `func TestProof(t *testalias.T) {
	t.Skip("not today")
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, "session"
	})
}`,
			want: "directly calls t.Skip",
		},
		{
			name: "testing short gate",
			body: `func TestProof(t *testalias.T) {
	if testalias.Short() {
		t.Skip("short")
	}
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, "session"
	})
}`,
			want: "directly calls testing.Short",
		},
		{
			name: "unallowed setup call",
			body: `func TestProof(t *testalias.T) {
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, fmtalias.Sprintf("%s", "session")
	})
}`,
			want: "runner factory callee fmt.Sprintf is not allowed",
		},
		{
			name: "unused allowed setup call",
			body: `func TestProof(t *testalias.T) {
	contractalias.RunProviderTests(t, func(_ *testalias.T) (any, any, string) {
		return runtimealias.NewFake(), nil, "session"
	})
}`,
			allowed: []SymbolRef{{ImportPath: "fmt", Name: "Sprintf"}},
			want:    "allowed proof call fmt.Sprintf is not used",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			file := tt.file
			if file == "" {
				file = "provider_test.go"
			}
			packageName := tt.packageName
			if packageName == "" {
				packageName = "fixture"
			}
			path := filepath.Join(root, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("package "+packageName+"\n"+imports+tt.body+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			entry := proofFixtureEntry(file, "TestProof")
			entry.Claims[0].Proof.AllowedCalls = tt.allowed
			err := ValidateProofRefs(root, []Entry{entry})
			if tt.want == "" {
				if err != nil {
					t.Fatalf("ValidateProofRefs() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ValidateProofRefs() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestValidateRequiresEveryPortContract(t *testing.T) {
	entry := validRuntimeEntry("runtime.fixture", "exact:fixture", ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	})
	entry.Claims = nil

	err := Validate([]Entry{entry})
	if err == nil || !strings.Contains(err.Error(), "missing required contract runtime.Provider") {
		t.Fatalf("Validate() error = %v, want missing required contract", err)
	}
}

func TestValidateRejectsUnknownCatalogName(t *testing.T) {
	entry := validRuntimeEntry("runtime.fixture", "exact:fixture", ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	})
	entry.Catalog.Name = "runtime.typo"

	err := Validate([]Entry{entry})
	if err == nil || !strings.Contains(err.Error(), "unknown catalog") {
		t.Fatalf("Validate() error = %v, want unknown-catalog error", err)
	}
}

func TestValidateRequiresProductionRoleForDiscoveryBindings(t *testing.T) {
	claim := ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	}

	tests := []struct {
		name  string
		entry Entry
	}{
		{
			name: "catalog",
			entry: func() Entry {
				entry := validRuntimeEntry("runtime.catalog", "exact:fixture", claim)
				entry.Roles = []Role{RoleReusableDouble}
				return entry
			}(),
		},
		{
			name: "source",
			entry: func() Entry {
				entry := validRuntimeEntry("runtime.source", "exact:fixture", claim)
				entry.Roles = []Role{RoleReusableDouble}
				entry.Catalog = nil
				entry.Source = &SourceRef{File: "fixture.go", Function: "newFixture", Reason: "fixture"}
				return entry
			}(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate([]Entry{tt.entry})
			if err == nil || !strings.Contains(err.Error(), "discovery binding requires role production_provider") {
				t.Fatalf("Validate() error = %v, want production-role error", err)
			}
		})
	}
}

func TestValidateRequiresReusableDoubleTypeWithReusableRole(t *testing.T) {
	t.Run("role without type", func(t *testing.T) {
		entry := reusableRuntimeEntry("runtime.fake", "exact:fake", "Fake", "NewFake")
		entry.DoubleType = nil
		err := Validate([]Entry{entry})
		if err == nil || !strings.Contains(err.Error(), "reusable_double role requires a double type") {
			t.Fatalf("Validate() error = %v, want missing-double-type error", err)
		}
	})

	t.Run("role without boundary", func(t *testing.T) {
		entry := reusableRuntimeEntry("runtime.fake", "exact:fake", "Fake", "NewFake")
		entry.DoubleBoundary = ""
		err := Validate([]Entry{entry})
		if err == nil || !strings.Contains(err.Error(), "reusable_double role requires a repository-relative double boundary") {
			t.Fatalf("Validate() error = %v, want missing-double-boundary error", err)
		}
	})

	t.Run("type without role", func(t *testing.T) {
		entry := reusableRuntimeEntry("runtime.fake", "exact:fake", "Fake", "NewFake")
		entry.Roles = []Role{RoleProductionProvider}
		err := Validate([]Entry{entry})
		if err == nil || !strings.Contains(err.Error(), "double type requires role reusable_double") {
			t.Fatalf("Validate() error = %v, want missing-reusable-role error", err)
		}
	})
}

func TestRenderMarkdownShowsReusableOnlyBoundary(t *testing.T) {
	entry := reusableRuntimeEntry("runtime.double.gated", "unused", "GatedFake", "NewGatedFake")
	entry.Roles = []Role{RoleReusableDouble}
	entry.Catalog = nil

	if err := Validate([]Entry{entry}); err != nil {
		t.Fatalf("Validate(reusable-only entry): %v", err)
	}
	got := RenderMarkdown([]Entry{entry})
	if !strings.Contains(got, "reusable: internal/runtime/fake.go") || strings.Contains(got, "invalid: no discovery binding") {
		t.Fatalf("RenderMarkdown(reusable-only entry) = %q, want honest reusable boundary", got)
	}
}

func TestValidateRejectsDuplicateSourceBindings(t *testing.T) {
	claim := ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	}
	first := validRuntimeEntry("runtime.source.first", "unused:first", claim)
	first.Catalog = nil
	first.Source = &SourceRef{File: "cmd/gc/providers.go", Function: "newFixture", Reason: "fixture"}
	second := validRuntimeEntry("runtime.source.second", "unused:second", claim)
	second.Catalog = nil
	second.Source = &SourceRef{File: "cmd/gc/./providers.go", Function: "newFixture", Reason: "same normalized source"}

	err := Validate([]Entry{first, second})
	if err == nil || !strings.Contains(err.Error(), "source binding cmd/gc/providers.go#newFixture is also owned") {
		t.Fatalf("Validate() error = %v, want duplicate-source error", err)
	}
}

func TestValidateRejectsContractNotRequiredByPort(t *testing.T) {
	entry := validRuntimeEntry("runtime.fixture", "exact:fixture", ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	})
	entry.Claims = append(entry.Claims, ContractClaim{
		Constructor:         entry.Constructors[0],
		Contract:            ContractID("runtime.Unknown"),
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	})

	err := Validate([]Entry{entry})
	if err == nil || !strings.Contains(err.Error(), "contract runtime.Unknown is not required by port runtime.Provider") {
		t.Fatalf("Validate() error = %v, want inapplicable-contract error", err)
	}
}

func TestValidateRequiresExactlyOneClaimPerConstructorContract(t *testing.T) {
	constructorA := SymbolRef{ImportPath: "example.test/provider", Name: "NewA"}
	constructorB := SymbolRef{ImportPath: "example.test/provider", Name: "NewB"}
	claim := func(constructor SymbolRef) ContractClaim {
		return ContractClaim{
			Constructor:         constructor,
			Contract:            ContractRuntimeProvider,
			Disposition:         DispositionNotApplicable,
			NotApplicableReason: "fixture",
		}
	}
	entry := Entry{
		ID:           "runtime.fixture",
		Roles:        []Role{RoleProductionProvider},
		Port:         PortRuntimeProvider,
		Constructors: []SymbolRef{constructorA, constructorB},
		Source: &SourceRef{
			File:     "fixture.go",
			Function: "newFixture",
			Reason:   "fixture",
		},
		Claims: []ContractClaim{claim(constructorA)},
	}

	t.Run("missing pair", func(t *testing.T) {
		err := Validate([]Entry{entry})
		if err == nil || !strings.Contains(err.Error(), "constructor example.test/provider.NewB is missing required contract runtime.Provider") {
			t.Fatalf("Validate() error = %v, want missing constructor-contract pair", err)
		}
	})

	t.Run("duplicate pair", func(t *testing.T) {
		duplicate := entry
		duplicate.Claims = []ContractClaim{claim(constructorA), claim(constructorA), claim(constructorB)}
		err := Validate([]Entry{duplicate})
		if err == nil || !strings.Contains(err.Error(), "constructor example.test/provider.NewA contract runtime.Provider is duplicated") {
			t.Fatalf("Validate() error = %v, want duplicate constructor-contract pair", err)
		}
	})

	t.Run("undeclared constructor", func(t *testing.T) {
		undeclared := entry
		undeclared.Claims = []ContractClaim{claim(constructorA), claim(constructorB), claim(SymbolRef{ImportPath: "example.test/provider", Name: "NewC"})}
		err := Validate([]Entry{undeclared})
		if err == nil || !strings.Contains(err.Error(), "constructor example.test/provider.NewC is not declared by the entry") {
			t.Fatalf("Validate() error = %v, want undeclared-constructor error", err)
		}
	})
}

func TestCatalogBindsFakeAndBothSubprocessConstructors(t *testing.T) {
	var fakeProof *ProofRef
	var subprocessProof *ProofRef
	var subprocessDefaultProof *ProofRef

	for _, entry := range Catalog() {
		for _, claim := range entry.Claims {
			switch {
			case entry.ID == "runtime.builtin.fake" && claim.Constructor == repoSymbol("internal/runtime", "NewFake"):
				if claim.Disposition != DispositionProved {
					t.Errorf("fake disposition = %q, want %q", claim.Disposition, DispositionProved)
				}
				fakeProof = claim.Proof
			case entry.ID == "runtime.builtin.subprocess" && claim.Constructor == repoSymbol("internal/runtime/subprocess", "NewSeamBackedWithDir"):
				if claim.Disposition != DispositionProved {
					t.Errorf("subprocess WithDir disposition = %q, want %q", claim.Disposition, DispositionProved)
				}
				subprocessProof = claim.Proof
			case entry.ID == "runtime.builtin.subprocess" && claim.Constructor == repoSymbol("internal/runtime/subprocess", "NewSeamBacked"):
				if claim.Disposition != DispositionProved {
					t.Errorf("subprocess default disposition = %q, want %q", claim.Disposition, DispositionProved)
				}
				subprocessDefaultProof = claim.Proof
			}
			if claim.Waiver != nil && claim.Waiver.Owner != runtimeContractWaiverOwner {
				t.Errorf("waiver owner drifted from runtimeContractWaiverOwner: got %q on %s", claim.Waiver.Owner, renderSymbolRef(claim.Constructor))
			}
			// Only subprocess has no input channel; every other provider is
			// held to real nudge delivery.
			noInput := claim.Proof != nil && claim.Proof.Options != nil && claim.Proof.Options.NudgeUnsupported
			if noInput != (entry.ID == "runtime.builtin.subprocess" && claim.Disposition == DispositionProved) {
				t.Errorf("%s proof declares NudgeUnsupported = %t, want it on the subprocess proofs only", renderSymbolRef(claim.Constructor), noInput)
			}
		}
	}
	if fakeProof == nil {
		t.Fatal("runtime.NewFake proof is missing")
	}
	if fakeProof.File != "internal/runtime/fake_conformance_test.go" || fakeProof.Test != "TestFakeConformance" {
		t.Errorf("runtime.NewFake proof = %s#%s, want fake conformance entrypoint", fakeProof.File, fakeProof.Test)
	}
	if subprocessProof == nil {
		t.Fatal("subprocess.NewSeamBackedWithDir proof is missing")
	}
	if subprocessProof.File != "internal/runtime/subprocess/seam_conformance_test.go" || subprocessProof.Test != "TestSubprocessSeamConformance" {
		t.Errorf("subprocess WithDir proof = %s#%s, want subprocess seam conformance entrypoint", subprocessProof.File, subprocessProof.Test)
	}
	if got, want := renderSymbolRefs(subprocessProof.AllowedCalls), "fmt.Sprintf, internal/testutil.ShortTempDir, sync/atomic.AddInt64"; got != want {
		t.Errorf("subprocess WithDir allowed calls = %q, want %q", got, want)
	}
	if subprocessDefaultProof == nil {
		t.Fatal("subprocess.NewSeamBacked proof is missing")
	}
	if subprocessDefaultProof.File != "internal/runtime/subprocess/seam_conformance_test.go" || subprocessDefaultProof.Test != "TestSubprocessDefaultDirSeamConformance" {
		t.Errorf("subprocess default proof = %s#%s, want subprocess default-directory conformance entrypoint", subprocessDefaultProof.File, subprocessDefaultProof.Test)
	}
	if got, want := renderSymbolRefs(subprocessDefaultProof.AllowedCalls), "fmt.Sprintf, os.Getpid, sync/atomic.AddInt64"; got != want {
		t.Errorf("subprocess default allowed calls = %q, want %q", got, want)
	}
}

func TestCatalogBindsACPWithDirAndDefersDefaultConstructor(t *testing.T) {
	var withDirProof *ProofRef
	var defaultWaiver *Waiver

	for _, entry := range Catalog() {
		if entry.ID != "runtime.builtin.acp" {
			continue
		}
		for _, claim := range entry.Claims {
			switch claim.Constructor {
			case repoSymbol("internal/runtime/acp", "NewSeamBackedWithDir"):
				if claim.Disposition != DispositionProved {
					t.Errorf("ACP WithDir disposition = %q, want %q", claim.Disposition, DispositionProved)
				}
				withDirProof = claim.Proof
			case repoSymbol("internal/runtime/acp", "NewSeamBacked"):
				if claim.Disposition != DispositionWaived {
					t.Errorf("ACP default disposition = %q, want %q", claim.Disposition, DispositionWaived)
				}
				defaultWaiver = claim.Waiver
			}
		}
	}

	if withDirProof == nil {
		t.Fatal("acp.NewSeamBackedWithDir proof is missing")
	}
	if withDirProof.File != "internal/runtime/acp/conformance_test.go" || withDirProof.Test != "TestACPConformance" {
		t.Errorf("ACP WithDir proof = %s#%s, want ACP conformance entrypoint", withDirProof.File, withDirProof.Test)
	}
	if got, want := renderSymbolRefs(withDirProof.AllowedCalls), "fmt.Sprintf, internal/runtime/acp.acpConformanceCommand, internal/runtime/acp.acpConformanceDir, sync/atomic.AddInt64"; got != want {
		t.Errorf("ACP WithDir allowed calls = %q, want %q", got, want)
	}
	if defaultWaiver == nil {
		t.Fatal("acp.NewSeamBacked waiver is missing")
	}
	if defaultWaiver.Owner != runtimeContractWaiverOwner {
		t.Errorf("ACP default waiver = %+v, want %s ownership", defaultWaiver, runtimeContractWaiverOwner)
	}
	// The default constructor now has its own direct proof attempt
	// (TestACPDefaultDirConformance); the reason must point to that gap
	// (currently: no clean Darwin-lane run yet, tracked by ga-csh74h) rather
	// than resting on the WithDir proof, which does not exercise NewSeamBacked.
	if strings.Contains(defaultWaiver.Reason, "WithDir proof does not exercise") {
		t.Errorf("ACP default waiver reason still reads as the pre-ga-uz5t3a.10 generic reason: %q", defaultWaiver.Reason)
	}
	if !strings.Contains(defaultWaiver.Reason, "TestACPDefaultDirConformance") {
		t.Errorf("ACP default waiver reason should name the implemented conformance test: %q", defaultWaiver.Reason)
	}
	if !strings.Contains(defaultWaiver.Reason, "ga-csh74h") {
		t.Errorf("ACP default waiver reason should name the tracked Darwin-lane blocker: %q", defaultWaiver.Reason)
	}
}

func TestCatalogBindsExecCompositionToSeamBackedContract(t *testing.T) {
	var proof *ProofRef
	var t3Proof *ProofRef

	for _, entry := range Catalog() {
		if entry.ID != "runtime.builtin.exec" {
			continue
		}
		for _, claim := range entry.Claims {
			switch claim.Constructor {
			case repoSymbol("internal/runtime/exec", "NewSeamBackedForCity"):
				if claim.Disposition != DispositionProved {
					t.Errorf("exec seam-backed disposition = %q, want %q", claim.Disposition, DispositionProved)
				}
				proof = claim.Proof
			case repoSymbol("internal/runtime/t3bridge", "NewSeamBacked"):
				if claim.Disposition != DispositionProved {
					t.Errorf("legacy T3 exec-prefix disposition = %q, want %q", claim.Disposition, DispositionProved)
				}
				t3Proof = claim.Proof
			}
		}
	}

	if proof == nil {
		t.Fatal("exec.NewSeamBackedForCity proof is missing")
	}
	if proof.File != "internal/runtime/exec/exec_test.go" || proof.Test != "TestExecConformance" {
		t.Errorf("exec.NewSeamBackedForCity proof = %s#%s, want exec conformance entrypoint", proof.File, proof.Test)
	}
	if got, want := renderSymbolRefs(proof.AllowedCalls), "fmt.Sprintf, internal/runtime/exec.execConformanceScript, sync/atomic.AddInt64"; got != want {
		t.Errorf("exec.NewSeamBackedForCity allowed calls = %q, want %q", got, want)
	}

	if t3Proof == nil {
		t.Fatal("legacy T3 exec-prefix proof is missing")
	}
	if t3Proof.File != "internal/runtime/t3bridge/conformance_test.go" || t3Proof.Test != "TestT3Bridge_RunProviderConformance" {
		t.Errorf("legacy T3 exec-prefix proof = %s#%s, want T3 bridge conformance entrypoint", t3Proof.File, t3Proof.Test)
	}
	if got, want := renderSymbolRefs(t3Proof.AllowedCalls), "internal/runtime/t3bridge.t3BridgeConformanceConfig, internal/runtime/t3bridge.t3BridgeConformanceCurrentSessionName, internal/runtime/t3bridge.t3BridgeConformanceNextSessionName"; got != want {
		t.Errorf("legacy T3 exec-prefix allowed calls = %q, want %q", got, want)
	}
	if t3Proof.Options == nil || !t3Proof.Options.DuplicateStartReconnects {
		t.Errorf("legacy T3 exec-prefix proof options = %+v, want DuplicateStartReconnects: true", t3Proof.Options)
	}
}

func TestCatalogBindsAutoCompositionToConformantFakes(t *testing.T) {
	var proof *ProofRef

	for _, entry := range Catalog() {
		if entry.ID != "runtime.composition.auto" {
			continue
		}
		for _, claim := range entry.Claims {
			if claim.Constructor != repoSymbol("internal/runtime/auto", "New") {
				continue
			}
			if claim.Disposition != DispositionProved {
				t.Errorf("auto composition disposition = %q, want %q", claim.Disposition, DispositionProved)
			}
			proof = claim.Proof
		}
	}

	if proof == nil {
		t.Fatal("auto.New proof is missing")
	}
	if proof.File != "internal/runtime/auto/conformance_test.go" || proof.Test != "TestAutoConformance" {
		t.Errorf("auto.New proof = %s#%s, want auto conformance entrypoint", proof.File, proof.Test)
	}
	if got, want := renderSymbolRefs(proof.AllowedCalls), "fmt.Sprintf, internal/runtime.NewFake, sync/atomic.AddInt64"; got != want {
		t.Errorf("auto.New allowed calls = %q, want %q", got, want)
	}
	// The conformance factory constructs auto.New without RouteACP, so the
	// shared contract only runs the default route; the scope keeps the rendered
	// ledger from overstating the proof as whole-composition coverage.
	if got, want := proof.Scope, "default-route conformance; ACP route covered by focused auto routing tests"; got != want {
		t.Errorf("auto.New proof scope = %q, want %q", got, want)
	}
}

func TestCatalogBindsHybridCompositionToLocalRoute(t *testing.T) {
	var proof *ProofRef
	var wrapper *ContractClaim

	for _, entry := range Catalog() {
		for i, claim := range entry.Claims {
			switch claim.Constructor {
			case repoSymbol("internal/runtime/hybrid", "New"):
				if entry.ID != "runtime.composition.hybrid" {
					t.Errorf("hybrid.New is claimed by %q, want runtime.composition.hybrid", entry.ID)
				}
				if claim.Disposition != DispositionProved {
					t.Errorf("hybrid composition disposition = %q, want %q", claim.Disposition, DispositionProved)
				}
				proof = claim.Proof
			case repoSymbol("cmd/gc", "newHybridProvider"):
				wrapper = &entry.Claims[i]
			}
		}
	}

	if proof == nil {
		t.Fatal("hybrid.New proof is missing")
	}
	if proof.File != "internal/runtime/hybrid/conformance_test.go" || proof.Test != "TestHybridConformance" {
		t.Errorf("hybrid.New proof = %s#%s, want hybrid conformance entrypoint", proof.File, proof.Test)
	}
	if got, want := renderSymbolRefs(proof.AllowedCalls), "fmt.Sprintf, internal/runtime.NewFake, sync/atomic.AddInt64"; got != want {
		t.Errorf("hybrid.New allowed calls = %q, want %q", got, want)
	}
	// The conformance factory routes every session to the local backend, so
	// the shared contract never reaches the remote route; the scope keeps the
	// rendered ledger from overstating the proof as whole-composition coverage.
	if got, want := proof.Scope, "local-route conformance via RunProviderTests; remote-route delegation covered separately by internal/runtime/hybrid's fake-backed unit tests"; got != want {
		t.Errorf("hybrid.New proof scope = %q, want %q", got, want)
	}

	// cmd/gc.newHybridProvider builds the K8s backend before it consults its
	// routing predicate, so the contract cannot run against the wrapper
	// without a Kubernetes client configuration. The proof above must not be
	// read as covering it: the wrapper stays waived, with its reason on record.
	if wrapper == nil {
		t.Fatal("cmd/gc.newHybridProvider claim is missing")
	}
	if wrapper.Disposition != DispositionWaived {
		t.Errorf("cmd/gc.newHybridProvider disposition = %q, want %q", wrapper.Disposition, DispositionWaived)
	}
	if wrapper.Waiver == nil || !strings.Contains(wrapper.Waiver.Reason, "K8s backend before") {
		t.Errorf("cmd/gc.newHybridProvider waiver = %+v, want a reason naming the K8s-before-routing construction order", wrapper.Waiver)
	}
}

func TestDiscoverRuntimeProviderDoublesUsesDeclaredPortIdentity(t *testing.T) {
	dir := writeRuntimeDoubleFixture(t, map[string]string{
		"runtime.go": `package runtime
type Provider interface { Run() }
`,
		"fake.go": `package runtime
type Fake struct{}
func (*Fake) Run() {}

type FakeAlias = Fake
type OtherFake Fake
type helper struct{}

func NewFake() *Fake { return nil }
func NewAlias() *FakeAlias { return nil }
func NewOther() *OtherFake { return nil }
func NewValue() Fake { return Fake{} }
func NewPair() (*Fake, error) { return nil, nil }
func newPrivate() *Fake { return nil }
func (helper) NewMethod() *Fake { return nil }
func NewShadow[Fake any]() *Fake { return nil }
func caller() {
	type Fake struct{}
	_ = func() *Fake { return nil }
}

type GatedFake struct{ *Fake }
func NewGatedFake() (*GatedFake, error) { return nil, nil }
func NewGatedValue() GatedFake { return GatedFake{} }

type Support struct{}
func NewSupport() *Support { return nil }
`,
		"constructors.go": `package runtime
func NewExternalFake() *Fake { return nil }
`,
	})

	got, err := DiscoverRuntimeProviderDoubles(dir)
	if err != nil {
		t.Fatalf("DiscoverRuntimeProviderDoubles: %v", err)
	}
	want := []ReusableDouble{
		{
			Type: repoSymbol("internal/runtime", "Fake"),
			Constructors: []SymbolRef{
				repoSymbol("internal/runtime", "NewAlias"),
				repoSymbol("internal/runtime", "NewExternalFake"),
				repoSymbol("internal/runtime", "NewFake"),
				repoSymbol("internal/runtime", "NewPair"),
			},
		},
		{
			Type: repoSymbol("internal/runtime", "GatedFake"),
			Constructors: []SymbolRef{
				repoSymbol("internal/runtime", "NewGatedFake"),
				repoSymbol("internal/runtime", "NewGatedValue"),
			},
		},
	}
	if gotText, wantText := renderReusableDoubles(got), renderReusableDoubles(want); gotText != wantText {
		t.Fatalf("doubles = %s, want %s", gotText, wantText)
	}
}

func TestDiscoverRuntimeProviderDoublesImportsProcessGroupDeclarations(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{
			name: "valid aliases",
			source: `package processgroup
import ("errors"; "time")
var ErrProcessNotConfirmedDead = errors.New("not confirmed dead")
const ManagedProcessReapGrace = 3 * time.Second
func ignoredBody() { missingBodySymbol() }
`,
		},
		{
			name: "missing alias target",
			source: `package processgroup
const ManagedProcessReapGrace = 3
`,
			want: "undefined: processgroup.ErrProcessNotConfirmedDead",
		},
		{
			name: "invalid dependency declaration",
			source: `package processgroup
var ErrProcessNotConfirmedDead MissingType
const ManagedProcessReapGrace = 3
`,
			want: "type-check declaration dependency",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "runtime")
			files := map[string]string{
				"runtime/runtime.go": `package runtime
import "github.com/gastownhall/gascity/internal/processgroup"
type Provider interface { Run() }
var ErrProcessNotConfirmedDead = processgroup.ErrProcessNotConfirmedDead
const ManagedProcessReapGrace = processgroup.ManagedProcessReapGrace
`,
				"runtime/fake.go": `package runtime
type Fake struct{}
func (*Fake) Run() {}
func NewFake() *Fake { return nil }
`,
				"processgroup/ownership.go": tt.source,
			}
			for name, source := range files {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := DiscoverRuntimeProviderDoubles(dir)
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("DiscoverRuntimeProviderDoubles() error = %v, want containing %q", err, tt.want)
				}
				return
			}
			if err != nil {
				t.Fatalf("DiscoverRuntimeProviderDoubles: %v", err)
			}
			want := []ReusableDouble{{
				Type:         repoSymbol("internal/runtime", "Fake"),
				Constructors: []SymbolRef{repoSymbol("internal/runtime", "NewFake")},
			}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("doubles = %v, want %v", got, want)
			}
		})
	}
}

func TestDiscoverRuntimeProviderDoublesFailsClosed(t *testing.T) {
	const provider = `package runtime
type Provider interface { Run() }
`
	const validDouble = `package runtime
type Fake struct{}
func (*Fake) Run() {}
func NewFake() *Fake { return nil }
`

	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name:  "boundary file renamed",
			files: map[string]string{"runtime.go": provider, "doubles.go": validDouble},
			want:  "designated runtime double boundary fake.go is missing",
		},
		{
			name:  "boundary package changed",
			files: map[string]string{"runtime.go": provider, "fake.go": strings.Replace(validDouble, "package runtime", "package other", 1)},
			want:  "fake.go must declare package runtime",
		},
		{
			name:  "provider declaration missing",
			files: map[string]string{"runtime.go": "package runtime\n", "fake.go": validDouble},
			want:  "runtime.Provider must be exactly one declared interface",
		},
		{
			name:  "provider is not an interface",
			files: map[string]string{"runtime.go": "package runtime\ntype Provider struct{}\n", "fake.go": validDouble},
			want:  "runtime.Provider must be exactly one declared interface",
		},
		{
			name:  "no exported provider double",
			files: map[string]string{"runtime.go": provider, "fake.go": "package runtime\ntype Support struct{}\n"},
			want:  "fake.go declares no exported runtime.Provider double",
		},
		{
			name: "provider double has no constructor",
			files: map[string]string{
				"runtime.go": provider,
				"fake.go":    "package runtime\ntype Fake struct{}\nfunc (*Fake) Run() {}\n",
			},
			want: "runtime provider double internal/runtime.Fake has no exported receiverless constructor",
		},
		{
			name: "declaration type error",
			files: map[string]string{
				"runtime.go": provider,
				"fake.go":    validDouble + "\nvar broken MissingType\n",
			},
			want: "type-check runtime double boundary",
		},
		{
			name: "generic boundary type",
			files: map[string]string{
				"runtime.go": provider,
				"fake.go": `package runtime
type GenericFake[T any] struct{}
func (*GenericFake[T]) Run() {}
func NewGenericFake[T any]() *GenericFake[T] { return nil }
`,
			},
			want: "generic exported type GenericFake in fake.go cannot be classified as a reusable provider double",
		},
		{
			name: "exported alias exposes untracked provider type",
			files: map[string]string{
				"runtime.go": provider,
				"fake.go": validDouble + `
type hiddenFake struct{ *Fake }
type GatedFake = hiddenFake
func NewGatedFake() *GatedFake { return nil }
`,
			},
			want: "exported provider alias GatedFake in fake.go resolves to an untracked concrete type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeRuntimeDoubleFixture(t, tt.files)
			_, err := DiscoverRuntimeProviderDoubles(dir)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("DiscoverRuntimeProviderDoubles() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestCompareReusableDoublesChecksConstructorsBothDirections(t *testing.T) {
	entries := []Entry{
		reusableRuntimeEntry("runtime.fake", "exact:fake", "Fake", "NewFake"),
		reusableRuntimeEntry("runtime.removed", "exact:removed", "Fake", "NewRemovedFake"),
	}
	discovered := []ReusableDouble{
		{
			Type: repoSymbol("internal/runtime", "Fake"),
			Constructors: []SymbolRef{
				repoSymbol("internal/runtime", "NewFake"),
				repoSymbol("internal/runtime", "NewFailFake"),
			},
		},
		{
			Type:         repoSymbol("internal/runtime", "GatedFake"),
			Constructors: []SymbolRef{repoSymbol("internal/runtime", "NewGatedFake")},
		},
	}

	err := CompareReusableDoubles(entries, discovered)
	if err == nil {
		t.Fatal("CompareReusableDoubles() succeeded, want missing and stale errors")
	}
	for _, want := range []string{
		"internal/runtime.NewFailFake is missing from the ledger",
		"internal/runtime.NewGatedFake is missing from the ledger",
		"internal/runtime.NewRemovedFake is not discovered for type boundary internal/runtime/fake.go",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("CompareReusableDoubles() error = %v, want containing %q", err, want)
		}
	}
}

func TestCompareReusableDoublesBindsConstructorToDeclaredType(t *testing.T) {
	entry := reusableRuntimeEntry("runtime.fake", "exact:fake", "Fake", "NewFake")
	discovered := []ReusableDouble{{
		Type:         repoSymbol("internal/runtime", "RenamedFake"),
		Constructors: []SymbolRef{repoSymbol("internal/runtime", "NewFake")},
	}}

	err := CompareReusableDoubles([]Entry{entry}, discovered)
	if err == nil || !strings.Contains(err.Error(), "internal/runtime.NewFake constructs internal/runtime.RenamedFake, ledger declares internal/runtime.Fake") {
		t.Fatalf("CompareReusableDoubles() error = %v, want declared-type drift", err)
	}
}

func TestCompareReusableDoublesRequiresReusableRole(t *testing.T) {
	entry := reusableRuntimeEntry("runtime.fake", "exact:fake", "Fake", "NewFake")
	entry.Roles = []Role{RoleProductionProvider}
	discovered := []ReusableDouble{{
		Type:         repoSymbol("internal/runtime", "Fake"),
		Constructors: []SymbolRef{repoSymbol("internal/runtime", "NewFake")},
	}}

	err := CompareReusableDoubles([]Entry{entry}, discovered)
	if err == nil || !strings.Contains(err.Error(), "internal/runtime.NewFake is missing from the ledger") {
		t.Fatalf("CompareReusableDoubles() error = %v, want reusable-role error", err)
	}
}

func TestCompareReusableDoublesRequiresDesignatedBoundary(t *testing.T) {
	entry := reusableRuntimeEntry("runtime.fake", "exact:fake", "Fake", "NewFake")
	entry.DoubleBoundary = "internal/runtime/other.go"
	discovered := []ReusableDouble{{
		Type:         repoSymbol("internal/runtime", "Fake"),
		Constructors: []SymbolRef{repoSymbol("internal/runtime", "NewFake")},
	}}

	err := CompareReusableDoubles([]Entry{entry}, discovered)
	if err == nil || !strings.Contains(err.Error(), `reusable double boundary is "internal/runtime/other.go", want "internal/runtime/fake.go"`) {
		t.Fatalf("CompareReusableDoubles() error = %v, want designated-boundary error", err)
	}
}

func TestCompareReusableDoublesRejectsDuplicateOwnership(t *testing.T) {
	entries := []Entry{
		reusableRuntimeEntry("runtime.fake.first", "exact:first", "Fake", "NewFake"),
		reusableRuntimeEntry("runtime.fake.second", "exact:second", "Fake", "NewFake"),
	}
	discovered := []ReusableDouble{{
		Type:         repoSymbol("internal/runtime", "Fake"),
		Constructors: []SymbolRef{repoSymbol("internal/runtime", "NewFake")},
	}}

	err := CompareReusableDoubles(entries, discovered)
	if err == nil || !strings.Contains(err.Error(), `internal/runtime.NewFake is owned by multiple ledger entries: "runtime.fake.first", "runtime.fake.second"`) {
		t.Fatalf("CompareReusableDoubles() error = %v, want duplicate ownership", err)
	}
}

func TestDiscoverRuntimeCatalogIsBoundedToBuildRuntimeRegistry(t *testing.T) {
	source := []byte(`package main
import (
	registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
	runtimealias "github.com/gastownhall/gascity/internal/runtime"
	execalias "github.com/gastownhall/gascity/internal/runtime/exec"
)
func buildRuntimeRegistry() {
	r := registryalias.New()
	fakeFactory := func() { return runtimealias.NewFake(), nil }
	must(r.Register("fake", fakeFactory))
	must(r.RegisterPrefix("exec:", func() { return execalias.NewSeamBacked("provider"), nil }))
	r.SetFallback(fakeFactory)
	return r
}

func runtimeRegistryForCity() {
	_ = r.Register("pack-runtime", func() { return runtimealias.NewFake(), nil })
}`)

	got, err := DiscoverRuntimeCatalog(source)
	if err != nil {
		t.Fatalf("DiscoverRuntimeCatalog: %v", err)
	}
	want := []RuntimeRegistration{
		{
			Key:          "exact:fake",
			Constructors: []SymbolRef{{ImportPath: moduleImportPath + "/internal/runtime", Name: "NewFake"}},
		},
		{
			Key:          "prefix:exec:",
			Constructors: []SymbolRef{{ImportPath: moduleImportPath + "/internal/runtime/exec", Name: "NewSeamBacked"}},
		},
	}
	if gotText, wantText := renderRegistrations(got), renderRegistrations(want); gotText != wantText {
		t.Fatalf("catalog = %v, want %v", got, want)
	}
}

func TestDiscoverRuntimeCatalogRequiresOneReceiverlessFunction(t *testing.T) {
	const imports = `import (
	registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
	runtimealias "github.com/gastownhall/gascity/internal/runtime"
)`
	const decoy = `
type decoy struct{}
func (decoy) buildRuntimeRegistry() {
	r := registryalias.New()
	factory := func() { return runtimealias.NewFailFake(), nil }
	must(r.Register("decoy", factory))
	r.SetFallback(factory)
	return r
}`
	const production = `
func buildRuntimeRegistry() {
	r := registryalias.New()
	factory := func() { return runtimealias.NewFake(), nil }
	must(r.Register("fake", factory))
	r.SetFallback(factory)
	return r
}`

	t.Run("receiver method is ignored", func(t *testing.T) {
		got, err := DiscoverRuntimeCatalog([]byte("package main\n" + imports + decoy + production))
		if err != nil {
			t.Fatalf("DiscoverRuntimeCatalog: %v", err)
		}
		if len(got) != 1 || got[0].Key != "exact:fake" {
			t.Fatalf("catalog = %v, want receiverless exact:fake function", got)
		}
	})

	t.Run("receiver method alone is rejected", func(t *testing.T) {
		_, err := DiscoverRuntimeCatalog([]byte("package main\n" + imports + decoy))
		if err == nil || !strings.Contains(err.Error(), "exactly one receiverless top-level function") {
			t.Fatalf("DiscoverRuntimeCatalog() error = %v, want receiverless-cardinality error", err)
		}
	})

	t.Run("duplicate receiverless functions are rejected", func(t *testing.T) {
		_, err := DiscoverRuntimeCatalog([]byte("package main\n" + imports + production + production))
		if err == nil || !strings.Contains(err.Error(), "exactly one receiverless top-level function") {
			t.Fatalf("DiscoverRuntimeCatalog() error = %v, want receiverless-cardinality error", err)
		}
	})
}

func TestDiscoverRuntimeCatalogRejectsNonLiteralKeys(t *testing.T) {
	source := []byte(`package main
import registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
func buildRuntimeRegistry() {
	r := registryalias.New()
	must(r.Register(providerName, func() { return newProvider(), nil }))
	return r
}`)

	_, err := DiscoverRuntimeCatalog(source)
	if err == nil || !strings.Contains(err.Error(), "literal string") {
		t.Fatalf("DiscoverRuntimeCatalog() error = %v, want literal-string error", err)
	}
}

func TestDiscoverRuntimeCatalogRejectsShadowedImportQualifier(t *testing.T) {
	source := []byte(`package main
import runtimealias "github.com/gastownhall/gascity/internal/runtime"
import registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
func buildRuntimeRegistry() {
	r := registryalias.New()
	must(r.Register("fake", func() {
		runtimealias := localProviderFactory{}
		return runtimealias.NewFake(), nil
	}))
	return r
}`)

	_, err := DiscoverRuntimeCatalog(source)
	if err == nil || !strings.Contains(err.Error(), "not an imported package") {
		t.Fatalf("DiscoverRuntimeCatalog() error = %v, want shadowed-import error", err)
	}
}

func TestDiscoverRuntimeCatalogRejectsUnledgeredFallbackConstructor(t *testing.T) {
	source := []byte(`package main
import (
	execalias "github.com/gastownhall/gascity/internal/runtime/exec"
	registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
	tmuxalias "github.com/gastownhall/gascity/internal/runtime/tmux"
)
func buildRuntimeRegistry() {
	r := registryalias.New()
	tmuxFactory := func() { return tmuxalias.NewSeamBackedWithConfig(), nil }
	fallbackFactory := func() { return execalias.NewSeamBacked("provider"), nil }
	must(r.Register("tmux", tmuxFactory))
	r.SetFallback(fallbackFactory)
	return r
}`)

	_, err := DiscoverRuntimeCatalog(source)
	if err == nil || !strings.Contains(err.Error(), "fallback constructor set") {
		t.Fatalf("DiscoverRuntimeCatalog() error = %v, want unledgered-fallback error", err)
	}
}

func TestDiscoverRuntimeCatalogFallbackFactoryPrecedesOptions(t *testing.T) {
	const prefix = `package main
import (
	registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
	tmuxalias "github.com/gastownhall/gascity/internal/runtime/tmux"
)
func buildRuntimeRegistry() {
	r := registryalias.New()
	tmuxFactory := func() { return tmuxalias.NewSeamBackedWithConfig(), nil }
	host := registryalias.WithHostCapabilities(nil)
	must(r.Register("tmux", tmuxFactory, host))
`
	withOptions, err := DiscoverRuntimeCatalog([]byte(prefix + "r.SetFallback(tmuxFactory, host)\nreturn r\n}"))
	if err != nil {
		t.Fatalf("DiscoverRuntimeCatalog(SetFallback with options) error = %v", err)
	}
	bare, err := DiscoverRuntimeCatalog([]byte(prefix + "r.SetFallback(tmuxFactory)\nreturn r\n}"))
	if err != nil {
		t.Fatalf("DiscoverRuntimeCatalog(bare SetFallback) error = %v", err)
	}
	if !reflect.DeepEqual(withOptions, bare) {
		t.Fatalf("registration options changed the discovered catalog:\nwith options: %+v\nbare:         %+v", withOptions, bare)
	}

	_, err = DiscoverRuntimeCatalog([]byte(prefix + "r.SetFallback()\nreturn r\n}"))
	if err == nil || !strings.Contains(err.Error(), "must have a factory") {
		t.Fatalf("DiscoverRuntimeCatalog(SetFallback without a factory) error = %v, want missing-factory error", err)
	}
}

func TestDiscoverRuntimeCatalogRequiresExactlyOneFallback(t *testing.T) {
	const prefix = `package main
import (
	registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
	runtimealias "github.com/gastownhall/gascity/internal/runtime"
)
func buildRuntimeRegistry() {
	r := registryalias.New()
	factory := func() { return runtimealias.NewFake(), nil }
	must(r.Register("fake", factory))
`
	tests := []struct {
		name     string
		fallback string
	}{
		{name: "missing"},
		{name: "duplicate", fallback: "r.SetFallback(factory)\nr.SetFallback(factory)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := []byte(prefix + tt.fallback + "\nreturn r\n}")
			_, err := DiscoverRuntimeCatalog(source)
			if err == nil || !strings.Contains(err.Error(), "exactly one SetFallback") {
				t.Fatalf("DiscoverRuntimeCatalog() error = %v, want fallback-cardinality error", err)
			}
		})
	}
}

func TestDiscoverRuntimeCatalogRejectsSuccessfulNilProviderReturn(t *testing.T) {
	const prefix = `package main
import (
	registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
	runtimealias "github.com/gastownhall/gascity/internal/runtime"
)
func buildRuntimeRegistry() {
	r := registryalias.New()
	factory := func(enabled bool) (any, error) {
		if enabled { return runtimealias.NewFake(), nil }
		RETURN
	}
	must(r.Register("fake", factory))
	r.SetFallback(factory)
	return r
}`

	t.Run("nil provider with nil error", func(t *testing.T) {
		source := []byte(strings.Replace(prefix, "RETURN", "return nil, nil", 1))
		_, err := DiscoverRuntimeCatalog(source)
		if err == nil || !strings.Contains(err.Error(), "nil provider with nil error") {
			t.Fatalf("DiscoverRuntimeCatalog() error = %v, want successful-nil-provider error", err)
		}
	})

	t.Run("nil provider with unconstrained error is rejected", func(t *testing.T) {
		source := []byte(strings.Replace(prefix, "RETURN", "var err error; return nil, err", 1))
		_, err := DiscoverRuntimeCatalog(source)
		if err == nil || !strings.Contains(err.Error(), "proven non-nil error guard") {
			t.Fatalf("DiscoverRuntimeCatalog() error = %v, want unproven-error error", err)
		}
	})

	t.Run("nil provider with typed nil error is rejected", func(t *testing.T) {
		source := []byte(strings.Replace(prefix, "RETURN", "return nil, error(nil)", 1))
		_, err := DiscoverRuntimeCatalog(source)
		if err == nil || !strings.Contains(err.Error(), "proven non-nil error guard") {
			t.Fatalf("DiscoverRuntimeCatalog() error = %v, want typed-nil-error error", err)
		}
	})

	t.Run("nil provider under non-nil error guard remains valid", func(t *testing.T) {
		source := []byte(strings.Replace(prefix, "RETURN", "var err error; if err != nil { return nil, err }; return runtimealias.NewFake(), nil", 1))
		if _, err := DiscoverRuntimeCatalog(source); err != nil {
			t.Fatalf("DiscoverRuntimeCatalog(guarded nil provider): %v", err)
		}
	})

	t.Run("nil provider after guarded error reassignment is rejected", func(t *testing.T) {
		source := []byte(strings.Replace(prefix, "RETURN", "var err error; if err != nil { err = nil; return nil, err }; return runtimealias.NewFake(), nil", 1))
		_, err := DiscoverRuntimeCatalog(source)
		if err == nil || !strings.Contains(err.Error(), "proven non-nil error guard") {
			t.Fatalf("DiscoverRuntimeCatalog() error = %v, want reassigned-error rejection", err)
		}
	})

	t.Run("nil provider after mutating guard conjunct is rejected", func(t *testing.T) {
		source := []byte(strings.Replace(prefix, "RETURN", "var err error; if err != nil && func() bool { err = nil; return true }() { return nil, err }; return runtimealias.NewFake(), nil", 1))
		_, err := DiscoverRuntimeCatalog(source)
		if err == nil || !strings.Contains(err.Error(), "proven non-nil error guard") {
			t.Fatalf("DiscoverRuntimeCatalog() error = %v, want mutating-conjunct rejection", err)
		}
	})
}

func TestDiscoverRuntimeCatalogBindsRegistryAndFactoriesByObject(t *testing.T) {
	const imports = `import (
	registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
	runtimealias "github.com/gastownhall/gascity/internal/runtime"
)`

	t.Run("registry variable may be renamed", func(t *testing.T) {
		source := []byte("package main\n" + imports + `
func buildRuntimeRegistry() {
	catalog := registryalias.New()
	factory := func() { return runtimealias.NewFake(), nil }
	must(catalog.Register("fake", factory))
	catalog.SetFallback(factory)
	return catalog
}`)
		got, err := DiscoverRuntimeCatalog(source)
		if err != nil {
			t.Fatalf("DiscoverRuntimeCatalog: %v", err)
		}
		if len(got) != 1 || got[0].Key != "exact:fake" {
			t.Fatalf("catalog = %v, want exact:fake", got)
		}
	})

	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "registry alias hides registration",
			body: `r := registryalias.New()
	alias := r
	must(alias.Register("hidden", func() { return runtimealias.NewFailFake(), nil }))
	must(r.Register("fake", func() { return runtimealias.NewFake(), nil }))
	return r`,
			want: "catalog mutation receiver is not the bound registry",
		},
		{
			name: "registry passed to helper",
			body: `r := registryalias.New()
	registerExtra(r)
	must(r.Register("fake", func() { return runtimealias.NewFake(), nil }))
	return r`,
			want: "registry binding escapes direct catalog operations",
		},
		{
			name: "shadowed registry receiver",
			body: `r := registryalias.New()
	{
		r := registryalias.New()
		must(r.Register("hidden", func() { return runtimealias.NewFailFake(), nil }))
	}
	must(r.Register("fake", func() { return runtimealias.NewFake(), nil }))
	return r`,
			want: "catalog mutation receiver is not the bound registry",
		},
		{
			name: "registry reassigned",
			body: `r := registryalias.New()
	r = registryalias.New()
	must(r.Register("fake", func() { return runtimealias.NewFake(), nil }))
	return r`,
			want: "runtime registry must be one direct local binding",
		},
		{
			name: "factory reassigned",
			body: `r := registryalias.New()
	factory := func() { return runtimealias.NewFake(), nil }
	factory = func() { return runtimealias.NewFailFake(), nil }
	must(r.Register("fake", factory))
	return r`,
			want: "factory binding escapes direct catalog use",
		},
		{
			name: "factory passed to helper",
			body: `r := registryalias.New()
	factory := func() { return runtimealias.NewFake(), nil }
	inspect(factory)
	must(r.Register("fake", factory))
	return r`,
			want: "factory binding escapes direct catalog use",
		},
		{
			name: "factory shadowed",
			body: `r := registryalias.New()
	factory := func() { return runtimealias.NewFake(), nil }
	{
		factory := func() { return runtimealias.NewFailFake(), nil }
		must(r.Register("fake", factory))
	}
	return r`,
			want: "must be a direct top-level operation",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := []byte("package main\n" + imports + "\nfunc buildRuntimeRegistry() {\n" + tt.body + "\n}")
			_, err := DiscoverRuntimeCatalog(source)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("DiscoverRuntimeCatalog() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestDiscoverRuntimeCatalogRejectsBareAndNamedProviderReturns(t *testing.T) {
	const prefix = `package main
import (
	registryalias "github.com/gastownhall/gascity/internal/runtime/registry"
	runtimealias "github.com/gastownhall/gascity/internal/runtime"
)
func buildRuntimeRegistry() {
	r := registryalias.New()
`
	tests := []struct {
		name    string
		factory string
	}{
		{name: "bare", factory: `func() (provider any, err error) { provider = runtimealias.NewFake(); return }`},
		{name: "named variable", factory: `func() (any, error) { provider := runtimealias.NewFake(); return provider, nil }`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := []byte(prefix + `must(r.Register("fake", ` + tt.factory + `))
	return r
}`)
			_, err := DiscoverRuntimeCatalog(source)
			if err == nil || !strings.Contains(err.Error(), "must directly call its constructor") {
				t.Fatalf("DiscoverRuntimeCatalog() error = %v, want direct-constructor return error", err)
			}
		})
	}
}

func TestCompareRuntimeCatalogRejectsConstructorDrift(t *testing.T) {
	claim := ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	}
	entry := validRuntimeEntry("runtime.fake", "exact:fake", claim)
	entry.Constructors = []SymbolRef{{ImportPath: moduleImportPath + "/internal/runtime", Name: "NewFake"}}
	discovered := []RuntimeRegistration{{
		Key:          "exact:fake",
		Constructors: []SymbolRef{{ImportPath: moduleImportPath + "/internal/runtime/exec", Name: "NewSeamBacked"}},
	}}

	err := CompareRuntimeCatalog([]Entry{entry}, discovered)
	if err == nil || !strings.Contains(err.Error(), "constructor set") {
		t.Fatalf("CompareRuntimeCatalog() error = %v, want constructor-set drift", err)
	}
}

func TestCompareRuntimeCatalogChecksBothDirections(t *testing.T) {
	claim := ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	}
	entries := []Entry{
		validRuntimeEntry("runtime.fake", "exact:fake", claim),
		validRuntimeEntry("runtime.stale", "exact:stale", claim),
	}

	err := CompareRuntimeCatalog(entries, []RuntimeRegistration{
		{
			Key:          "exact:fake",
			Constructors: append([]SymbolRef(nil), entries[0].Constructors...),
		},
		{
			Key:          "prefix:exec:",
			Constructors: []SymbolRef{{ImportPath: moduleImportPath + "/internal/runtime/exec", Name: "NewSeamBacked"}},
		},
	})
	if err == nil {
		t.Fatal("CompareRuntimeCatalog() succeeded, want missing and stale errors")
	}
	for _, want := range []string{"prefix:exec: is missing from the ledger", "exact:stale is not registered"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("CompareRuntimeCatalog() error = %v, want containing %q", err, want)
		}
	}
}

func TestCompareRuntimeCatalogRejectsUnknownCatalogAndMissingProductionRole(t *testing.T) {
	claim := ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	}
	unknown := validRuntimeEntry("runtime.unknown", "exact:unknown", claim)
	unknown.Catalog.Name = "runtime.typo"
	nonProduction := validRuntimeEntry("runtime.non-production", "exact:fake", claim)
	nonProduction.Roles = []Role{RoleReusableDouble}

	err := CompareRuntimeCatalog([]Entry{unknown, nonProduction}, []RuntimeRegistration{{
		Key:          "exact:fake",
		Constructors: append([]SymbolRef(nil), nonProduction.Constructors...),
	}})
	if err == nil {
		t.Fatal("CompareRuntimeCatalog() succeeded, want discovery-classification errors")
	}
	for _, want := range []string{"unknown catalog", "requires role production_provider"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("CompareRuntimeCatalog() error = %v, want containing %q", err, want)
		}
	}
}

func TestValidateSourceRefsBindsManualCompositionConstructor(t *testing.T) {
	root := t.TempDir()
	entry := Entry{
		ID:           "runtime.composition.auto",
		Roles:        []Role{RoleProductionProvider},
		Port:         PortRuntimeProvider,
		Constructors: []SymbolRef{{ImportPath: moduleImportPath + "/internal/runtime/auto", Name: "New"}},
		Source: &SourceRef{
			File:     "cmd/gc/providers.go",
			Function: "resolveSessionTransportProvider",
			Reason:   "conditional transport composition is outside the runtime registry",
		},
	}

	const imports = `import (
	autoalias "github.com/gastownhall/gascity/internal/runtime/auto"
	otheralias "github.com/gastownhall/gascity/internal/runtime/other"
)`
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "valid bound return",
			body: `if enabled {
		p := autoalias.New(base, acp)
		p.RouteACP("worker")
		return p, nil
	}
	return base, nil`,
		},
		{
			name: "deleted constructor",
			body: `return base, nil`,
			want: "requires exactly one constructor call",
		},
		{
			name: "replaced constructor",
			body: `return otheralias.New(base, acp), nil`,
			want: "requires exactly one constructor call",
		},
		{
			name: "extra constructor",
			body: `extra := autoalias.NewOther(base, acp)
		_ = extra
		return autoalias.New(base, acp), nil`,
			want: "requires exactly one constructor call",
		},
		{
			name: "dead constructor closure",
			body: `dead := func() any { return autoalias.New(base, acp) }
		_ = dead
		return base, nil`,
			want: "requires exactly one constructor call",
		},
		{
			name: "discarded constructor",
			body: `autoalias.New(base, acp)
		return base, nil`,
			want: "must directly return or bind its constructor result",
		},
		{
			name: "different provider returned",
			body: `p := autoalias.New(base, acp)
		return other, nil`,
			want: "result is not returned",
		},
		{
			name: "reachable conditional discard",
			body: `p := autoalias.New(base, acp)
		if enabled { return p, nil }
		return other, nil`,
			want: "unconditional direct return in the same lexical block",
		},
		{
			name: "conditional direct constructor return",
			body: `if enabled { return autoalias.New(base, acp), nil }
		return base, nil`,
		},
		{
			name: "wrapped constructor return",
			body: `return otheralias.Wrap(autoalias.New(base, acp)), nil`,
			want: "must directly return or bind its constructor result",
		},
		{
			name: "aliased constructor result",
			body: `p := autoalias.New(base, acp)
	alias := p
	_ = alias
	return p, nil`,
			want: "escapes its direct return path",
		},
		{
			name: "reassigned constructor result",
			body: `p := autoalias.New(base, acp)
	p = other
	return p, nil`,
			want: "escapes its direct return path",
		},
		{
			name: "captured constructor result",
			body: `p := autoalias.New(base, acp)
	use := func() { _ = p }
	_ = use
	return p, nil`,
			want: "escapes its direct return path",
		},
		{
			name: "goroutine method escape",
			body: `p := autoalias.New(base, acp)
	go p.RouteACP("worker")
	return p, nil`,
			want: "escapes its direct return path",
		},
		{
			name: "unrelated same-name shadow",
			body: `p := autoalias.New(base, acp)
	if enabled {
		p := other
		_ = p
	}
	return p, nil`,
		},
		{
			name: "shadowed constructor qualifier",
			body: `if enabled {
		autoalias := other
		return autoalias.New(base, acp), nil
	}
	return base, nil`,
			want: "requires exactly one constructor call",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(root, strings.ReplaceAll(tt.name, " ", "-"), "cmd/gc")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			source := "package main\n" + imports + "\nfunc resolveSessionTransportProvider() {\n" + tt.body + "\n}\n"
			if err := os.WriteFile(filepath.Join(dir, "providers.go"), []byte(source), 0o644); err != nil {
				t.Fatal(err)
			}
			err := ValidateSourceRefs(filepath.Dir(filepath.Dir(dir)), []Entry{entry})
			if tt.want == "" {
				if err != nil {
					t.Fatalf("ValidateSourceRefs(valid): %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ValidateSourceRefs() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestCatalogMatchesProductionWiringAndDocumentation(t *testing.T) {
	root := repoRoot(t)
	entries := Catalog()
	// Structure only: the waiver dates are judged against today by
	// internal/testpolicy/waiverexpiry, the one never-cached date check, so
	// this test's verdict cannot go stale on the calendar.
	if err := Validate(entries); err != nil {
		t.Fatalf("Validate(Catalog): %v", err)
	}

	runtimeSource, err := os.ReadFile(filepath.Join(root, "cmd/gc/runtime_registry.go"))
	if err != nil {
		t.Fatal(err)
	}
	discovered, err := DiscoverRuntimeCatalog(runtimeSource)
	if err != nil {
		t.Fatalf("DiscoverRuntimeCatalog: %v", err)
	}
	if err := CompareRuntimeCatalog(entries, discovered); err != nil {
		t.Fatalf("CompareRuntimeCatalog: %v", err)
	}
	doubles, err := DiscoverRuntimeProviderDoubles(filepath.Join(root, "internal/runtime"))
	if err != nil {
		t.Fatalf("DiscoverRuntimeProviderDoubles: %v", err)
	}
	if err := CompareReusableDoubles(entries, doubles); err != nil {
		t.Fatalf("CompareReusableDoubles: %v", err)
	}
	if err := ValidateSourceRefs(root, entries); err != nil {
		t.Fatalf("ValidateSourceRefs: %v", err)
	}
	if err := ValidateProofRefs(root, entries); err != nil {
		t.Fatalf("ValidateProofRefs: %v", err)
	}
	testingMDPath := filepath.Join(root, "TESTING.md")
	doc, err := os.ReadFile(testingMDPath)
	if err != nil {
		t.Fatal(err)
	}
	if *updateLedgerDoc {
		updated, err := ReplaceMarkdownBlock(string(doc), RenderMarkdown(entries))
		if err != nil {
			t.Fatalf("replace TESTING.md ledger block: %v", err)
		}
		if updated != string(doc) {
			if err := os.WriteFile(testingMDPath, []byte(updated), 0o644); err != nil {
				t.Fatalf("write TESTING.md: %v", err)
			}
			doc = []byte(updated)
		}
	}
	if err := CheckMarkdown(string(doc), entries); err != nil {
		t.Fatalf("CheckMarkdown: %v", err)
	}
}

func proofFixtureEntry(file, test string) Entry {
	constructor := repoSymbol("internal/runtime", "NewFake")
	return Entry{
		ID:           "runtime.proof-fixture",
		Roles:        []Role{RoleProductionProvider},
		Port:         PortRuntimeProvider,
		Constructors: []SymbolRef{constructor},
		Source: &SourceRef{
			File:     "fixture.go",
			Function: "newFixture",
			Reason:   "fixture",
		},
		Claims: []ContractClaim{{
			Constructor: constructor,
			Contract:    ContractRuntimeProvider,
			Disposition: DispositionProved,
			Proof: &ProofRef{
				File:   file,
				Test:   test,
				Runner: runtimeProviderRunner,
			},
		}},
	}
}

func TestCatalogReturnsIndependentEntries(t *testing.T) {
	first := Catalog()
	first[0].Roles[0] = RoleReusableDouble
	first[0].Constructors[0].Name = "MutatedConstructor"
	first[0].DoubleType.Name = "MutatedDouble"
	first[0].Catalog.Name = "mutated.catalog"
	first[0].Claims[0].Contract = ContractID("mutated.contract")
	first[0].Claims[0].Proof.File = "mutated-proof.go"
	first[0].Claims[0].Proof.AllowedCalls[0].Name = "MutatedCall"
	// Catalog()[5] is k8s, an entry whose runtime.Provider claim is still waived.
	first[5].Claims[0].Waiver.Owner = "mutated-owner"
	first[len(first)-1].Source.Function = "mutatedSource"

	second := Catalog()
	if second[0].Roles[0] != RoleProductionProvider {
		t.Errorf("Catalog() role leaked mutation: %q", second[0].Roles[0])
	}
	if second[0].Constructors[0].Name != "NewFake" {
		t.Errorf("Catalog() constructor leaked mutation: %q", second[0].Constructors[0].Name)
	}
	if second[0].DoubleType == nil || second[0].DoubleType.Name != "Fake" {
		t.Errorf("Catalog() double type leaked mutation: %v", second[0].DoubleType)
	}
	if second[0].Catalog.Name != RuntimeBuiltinCatalog {
		t.Errorf("Catalog() catalog leaked mutation: %q", second[0].Catalog.Name)
	}
	if second[0].Claims[0].Contract != ContractRuntimeProvider {
		t.Errorf("Catalog() claim leaked mutation: %q", second[0].Claims[0].Contract)
	}
	if second[0].Claims[0].Proof == nil || second[0].Claims[0].Proof.File != "internal/runtime/fake_conformance_test.go" {
		t.Errorf("Catalog() proof leaked mutation: %v", second[0].Claims[0].Proof)
	}
	if got := second[0].Claims[0].Proof.AllowedCalls[0].Name; got != "Sprintf" {
		t.Errorf("Catalog() proof allowed call leaked mutation: %q", got)
	}
	if second[5].Claims[0].Waiver.Owner != runtimeContractWaiverOwner {
		t.Errorf("Catalog() waiver leaked mutation: %q", second[5].Claims[0].Waiver.Owner)
	}
	if second[len(second)-1].Source.Function != "newHybridProvider" {
		t.Errorf("Catalog() source leaked mutation: %q", second[len(second)-1].Source.Function)
	}
}

func TestCheckMarkdownRejectsDrift(t *testing.T) {
	entries := []Entry{validRuntimeEntry("runtime.fake", "exact:fake", ContractClaim{
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	})}
	doc := MarkdownStart + "\nstale\n" + MarkdownEnd

	err := CheckMarkdown(doc, entries)
	if err == nil || !strings.Contains(err.Error(), "does not match the provider ledger") {
		t.Fatalf("CheckMarkdown() error = %v, want drift error", err)
	}
	if !strings.Contains(err.Error(), RenderMarkdown(entries)) {
		t.Fatalf("CheckMarkdown() error = %v, want actionable expected block", err)
	}
}

func TestReplaceMarkdownBlockRewritesOnlyTheMarkedBlock(t *testing.T) {
	doc := "before\n" + MarkdownStart + "\nstale\n" + MarkdownEnd + "\nafter\n"
	replacement := MarkdownStart + "\nfresh\n" + MarkdownEnd

	got, err := ReplaceMarkdownBlock(doc, replacement)
	if err != nil {
		t.Fatalf("ReplaceMarkdownBlock: %v", err)
	}
	if want := "before\n" + replacement + "\nafter\n"; got != want {
		t.Fatalf("ReplaceMarkdownBlock() = %q, want %q", got, want)
	}
}

func TestReplaceMarkdownBlockRejectsMissingMarkers(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{"no markers", "plain document\n", "exactly one"},
		{"duplicated start", MarkdownStart + MarkdownStart + MarkdownEnd, "exactly one"},
		{"out of order", MarkdownEnd + "\nbody\n" + MarkdownStart, "out of order"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReplaceMarkdownBlock(tt.doc, "replacement")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ReplaceMarkdownBlock(%q) error = %v, want containing %q", tt.doc, err, tt.want)
			}
		})
	}
}

func validRuntimeEntry(id, key string, claim ContractClaim) Entry {
	if claim.Constructor == (SymbolRef{}) {
		claim.Constructor = SymbolRef{ImportPath: "example.test/provider", Name: "New"}
	}
	return Entry{
		ID:           id,
		Roles:        []Role{RoleProductionProvider},
		Port:         PortRuntimeProvider,
		Constructors: []SymbolRef{claim.Constructor},
		Catalog:      &CatalogRef{Name: RuntimeBuiltinCatalog, Key: key},
		Claims:       []ContractClaim{claim},
	}
}

func reusableRuntimeEntry(id, key, typeName, constructorName string) Entry {
	constructor := repoSymbol("internal/runtime", constructorName)
	entry := validRuntimeEntry(id, key, ContractClaim{
		Constructor:         constructor,
		Contract:            ContractRuntimeProvider,
		Disposition:         DispositionNotApplicable,
		NotApplicableReason: "fixture",
	})
	entry.Roles = append(entry.Roles, RoleReusableDouble)
	doubleType := repoSymbol("internal/runtime", typeName)
	entry.DoubleType = &doubleType
	entry.DoubleBoundary = runtimeDoubleBoundaryPath
	return entry
}

func writeRuntimeDoubleFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func renderReusableDoubles(doubles []ReusableDouble) string {
	rows := make([]string, 0, len(doubles))
	for _, double := range doubles {
		rows = append(rows, renderSymbolRef(double.Type)+"="+renderSymbolRefs(double.Constructors))
	}
	return strings.Join(rows, ";")
}

func renderRegistrations(registrations []RuntimeRegistration) string {
	var rows []string
	for _, registration := range registrations {
		var symbols []string
		for _, ref := range registration.Constructors {
			symbols = append(symbols, ref.ImportPath+"."+ref.Name)
		}
		rows = append(rows, registration.Key+"="+strings.Join(symbols, "+"))
	}
	return strings.Join(rows, ",")
}

func repoRoot(t *testing.T) string {
	t.Helper()
	// GC_TEST_REPO_ROOT lets `bazel test` point whole-repo scan guards at a
	// real checkout; runfiles trees cannot stand in for the repository.
	if root := bazeltest.OverrideRoot(); root != "" {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
			t.Fatalf("GC_TEST_REPO_ROOT=%s has no go.mod: %v", root, err)
		}
		return root
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repository root")
		}
		dir = parent
	}
}

// TestValidateRequiresOptionsProofToUseOptionsRunner pins the ledger-level
// pairing of ProofRef.Options and ProofRef.Runner: a proof that declares
// options must name RunProviderTestsWithOptions, and a proof that declares
// none must name RunProviderTests.
func TestValidateRequiresOptionsProofToUseOptionsRunner(t *testing.T) {
	tests := []struct {
		name    string
		options *ProofOptions
		runner  SymbolRef
		want    string
	}{
		{
			name:    "options declared with the plain runner",
			options: &ProofOptions{DuplicateStartReconnects: true},
			runner:  runtimeProviderRunner,
			want:    "proof runner is internal/runtime/runtimetest.RunProviderTests, want internal/runtime/runtimetest.RunProviderTestsWithOptions",
		},
		{
			name:   "no options declared with the options runner",
			runner: runtimeProviderRunnerWithOptions,
			want:   "proof runner is internal/runtime/runtimetest.RunProviderTestsWithOptions, want internal/runtime/runtimetest.RunProviderTests",
		},
		{
			name:    "options declared with the options runner",
			options: &ProofOptions{DuplicateStartReconnects: true},
			runner:  runtimeProviderRunnerWithOptions,
		},
		{
			name:   "no options declared with the plain runner",
			runner: runtimeProviderRunner,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := validRuntimeEntry("runtime.fixture", "exact:fixture", ContractClaim{
				Contract:    ContractRuntimeProvider,
				Disposition: DispositionProved,
				Proof: &ProofRef{
					File:    "internal/runtime/fake_conformance_test.go",
					Test:    "TestFakeConformance",
					Runner:  tt.runner,
					Options: tt.options,
				},
			})
			err := Validate([]Entry{entry})
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

// TestValidateProofRefsChecksContractRunnerOptions pins the options-literal
// rules the AST proof validator applies to RunProviderTestsWithOptions: the
// third argument must be an inline runtimetest.Options literal that sets only
// DuplicateStartReconnects, to a literal bool equal to the ledger's
// ProofOptions, so a proved claim cannot hide a skip or a weakened
// expectation behind a runner option the static check cannot read.
func TestValidateProofRefsChecksContractRunnerOptions(t *testing.T) {
	const imports = `import (
	fmtalias "fmt"
	runtimealias "github.com/gastownhall/gascity/internal/runtime"
	contractalias "github.com/gastownhall/gascity/internal/runtime/runtimetest"
	testalias "testing"
)
`
	reconnects := &ProofOptions{DuplicateStartReconnects: true}
	noInput := &ProofOptions{NudgeUnsupported: true}
	noKnob := &ProofOptions{}
	tests := []struct {
		name     string
		options  *ProofOptions
		preamble string
		trailing string
		want     string
	}{
		{
			name:     "explicit true matching the ledger",
			options:  reconnects,
			trailing: `, contractalias.Options{DuplicateStartReconnects: true}`,
		},
		{
			name:     "empty literal when the ledger declares no knob",
			options:  noKnob,
			trailing: `, contractalias.Options{}`,
		},
		{
			name:     "explicit false when the ledger declares no knob",
			options:  noKnob,
			trailing: `, contractalias.Options{DuplicateStartReconnects: false}`,
		},
		{
			name:    "options argument missing",
			options: reconnects,
			want:    "requires the test parameter, one inline factory, and an options literal",
		},
		{
			name:     "extra argument after the options literal",
			options:  reconnects,
			trailing: `, contractalias.Options{DuplicateStartReconnects: true}, "extra"`,
			want:     "requires the test parameter, one inline factory, and an options literal",
		},
		{
			name:     "options passed without being declared",
			trailing: `, contractalias.Options{DuplicateStartReconnects: true}`,
			want:     "requires the test parameter and one inline factory",
		},
		{
			name:     "options held in a variable",
			options:  reconnects,
			preamble: "var opts contractalias.Options\n",
			trailing: `, opts`,
			want:     "options argument must be an inline internal/runtime/runtimetest.Options composite literal",
		},
		{
			name:     "options literal of another package's type",
			options:  reconnects,
			trailing: `, fmtalias.Options{DuplicateStartReconnects: true}`,
			want:     "options argument must be an inline internal/runtime/runtimetest.Options composite literal",
		},
		{
			name:     "options literal of an unqualified local type",
			options:  reconnects,
			trailing: `, Options{DuplicateStartReconnects: true}`,
			want:     "options argument must be an inline internal/runtime/runtimetest.Options composite literal",
		},
		{
			name:     "options literal that is not a named type",
			options:  reconnects,
			trailing: `, []bool{true}`,
			want:     "options argument must be an inline internal/runtime/runtimetest.Options composite literal",
		},
		{
			name:     "positional field",
			options:  reconnects,
			trailing: `, contractalias.Options{true}`,
			want:     "options literal fields must use key: value form",
		},
		{
			name:     "non-identifier field key",
			options:  reconnects,
			trailing: `, contractalias.Options{"DuplicateStartReconnects": true}`,
			want:     "options literal has a non-identifier field key",
		},
		{
			name:     "SkipStartError beside the knob",
			options:  reconnects,
			trailing: `, contractalias.Options{DuplicateStartReconnects: true, SkipStartError: func(error) bool { return true }}`,
			want:     "options literal field SkipStartError is not allowed",
		},
		{
			name:     "SkipStartError without the knob",
			options:  reconnects,
			trailing: `, contractalias.Options{SkipStartError: func(error) bool { return true }}`,
			want:     "options literal field SkipStartError is not allowed",
		},
		{
			name:     "knob set from a variable",
			options:  reconnects,
			preamble: "var reconnect bool\n",
			trailing: `, contractalias.Options{DuplicateStartReconnects: reconnect}`,
			want:     "options field DuplicateStartReconnects must be a literal bool",
		},
		{
			name:     "knob set from an expression",
			options:  reconnects,
			trailing: `, contractalias.Options{DuplicateStartReconnects: !false}`,
			want:     "options field DuplicateStartReconnects must be a literal bool",
		},
		{
			name:     "knob false where the ledger declares true",
			options:  reconnects,
			trailing: `, contractalias.Options{DuplicateStartReconnects: false}`,
			want:     "options field DuplicateStartReconnects is false, want true",
		},
		{
			name:     "knob true where the ledger declares none",
			options:  noKnob,
			trailing: `, contractalias.Options{DuplicateStartReconnects: true}`,
			want:     "options field DuplicateStartReconnects is true, want false",
		},
		{
			name:     "knob omitted where the ledger declares true",
			options:  reconnects,
			trailing: `, contractalias.Options{}`,
			want:     "options literal must set DuplicateStartReconnects: true explicitly",
		},
		{
			name:     "no input channel matching the ledger",
			options:  noInput,
			trailing: `, contractalias.Options{NudgeUnsupported: true}`,
		},
		{
			name:     "no input channel where the ledger declares none",
			options:  noKnob,
			trailing: `, contractalias.Options{NudgeUnsupported: true}`,
			want:     "options field NudgeUnsupported is true, want false",
		},
		{
			name:     "no input channel omitted where the ledger declares it",
			options:  noInput,
			trailing: `, contractalias.Options{}`,
			want:     "options literal must set NudgeUnsupported: true explicitly",
		},
		{
			name:     "no input channel set from a variable",
			options:  noInput,
			preamble: "var unsupported bool\n",
			trailing: `, contractalias.Options{NudgeUnsupported: unsupported}`,
			want:     "options field NudgeUnsupported must be a literal bool",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			body := "func TestProof(t *testalias.T) {\n" + tt.preamble +
				"contractalias.RunProviderTestsWithOptions(t, func(_ *testalias.T) (any, any, string) {\n" +
				"return runtimealias.NewFake(), nil, \"session\"\n}" + tt.trailing + ")\n}\n"
			if err := os.WriteFile(filepath.Join(root, "provider_test.go"), []byte("package fixture\n"+imports+body), 0o600); err != nil {
				t.Fatal(err)
			}
			entry := proofFixtureEntry("provider_test.go", "TestProof")
			entry.Claims[0].Proof.Runner = runtimeProviderRunnerWithOptions
			entry.Claims[0].Proof.Options = tt.options
			err := ValidateProofRefs(root, []Entry{entry})
			if tt.want == "" {
				if err != nil {
					t.Fatalf("ValidateProofRefs() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ValidateProofRefs() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}
