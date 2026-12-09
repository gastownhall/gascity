package beads

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	beadsschema "github.com/steveyegge/beads/schema"

	"github.com/gastownhall/gascity/internal/beads/contract"
)

// BD_IGNORE_SCHEMA_SKEW turns off the linked library's only forward-drift
// guard (beads v1.3.2 CheckForwardDrift). With it set, an open of a v74 store
// by the v66 library would succeed and issue old-shape SQL, so the factory
// must never reach the native open — nor even preflight.
func TestOpenStoreAtForCityIgnoreSchemaSkewEnvRefusesNativeOpen(t *testing.T) {
	for _, value := range []string{"1", "true", "yes"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(nativeForceFallbackEnv, "")
			t.Setenv(BDIgnoreSchemaSkewEnv, value)
			bd := NewMemStore()
			checker := factoryPreflightChecker("/city", factoryPreflightDoltMetadata(), contract.PreflightBDContext{Backend: "dolt", DoltMode: "server"})
			checker.BDContext = func(string) (contract.PreflightBDContext, error) {
				t.Fatal("preflight ran while BD_IGNORE_SCHEMA_SKEW is set")
				return contract.PreflightBDContext{}, nil
			}
			result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
				ScopeRoot:        "/city",
				Provider:         "bd",
				PreflightChecker: checker,
				OpenBdStore:      func() (Store, error) { return bd, nil },
				OpenNativeStore: func() (Store, error) {
					t.Fatal("native open attempted while BD_IGNORE_SCHEMA_SKEW is set")
					return nil, nil
				},
			})
			if err != nil {
				t.Fatalf("OpenStoreAtForCity: %v", err)
			}
			if result.Store != Store(bd) || result.Diagnostic.Store != storeNameBdStore {
				t.Fatalf("store = %T / %q, want the bd store", result.Store, result.Diagnostic.Store)
			}
			if result.Diagnostic.PreflightGate != BeadsGateIgnoreSchemaSkewEnv {
				t.Fatalf("gate = %q, want %q", result.Diagnostic.PreflightGate, BeadsGateIgnoreSchemaSkewEnv)
			}
			if !strings.Contains(result.Diagnostic.PreflightReason, "BD_IGNORE_SCHEMA_SKEW") {
				t.Fatalf("reason = %q, want it to name the variable", result.Diagnostic.PreflightReason)
			}
			if result.Diagnostic.ExpectedFallback {
				t.Fatal("ExpectedFallback = true; an operator-set skew override is not an expected fallback")
			}
		})
	}
}

func TestOpenStoreAtForCityIgnoreSchemaSkewFalseyValuesDoNotRefuse(t *testing.T) {
	for _, value := range []string{"", "0", "false", " FALSE "} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			t.Setenv(nativeForceFallbackEnv, "")
			t.Setenv(BDIgnoreSchemaSkewEnv, value)
			native := NewMemStore()
			result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
				ScopeRoot:        "/city",
				Provider:         "bd",
				PreflightChecker: factoryPreflightChecker("/city", factoryPreflightDoltMetadata(), contract.PreflightBDContext{Backend: "dolt", DoltMode: "server"}),
				OpenBdStore: func() (Store, error) {
					t.Fatal("bd store opened for a native-eligible scope")
					return nil, nil
				},
				OpenNativeStore: func() (Store, error) { return native, nil },
			})
			if err != nil {
				t.Fatalf("OpenStoreAtForCity: %v", err)
			}
			if result.Store != Store(native) {
				t.Fatalf("store = %T, want native", result.Store)
			}
		})
	}
}

// A store migrated past the linked library (v74 under a v66 library) makes the
// native open fail with the library's SchemaSkewError. That is an expected,
// named fallback, logged at Debug rather than a WARN on every open.
func TestOpenStoreAtForCitySchemaSkewOpenErrorUsesSchemaSkewGate(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	t.Setenv(BDIgnoreSchemaSkewEnv, "")
	var logs bytes.Buffer
	bd := NewMemStore()
	skew := &beadsschema.SchemaSkewError{DBVersion: 74, BinaryVersion: 66}
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        "/city",
		Provider:         "bd",
		Logger:           slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		PreflightChecker: factoryPreflightChecker("/city", factoryPreflightDoltMetadata(), contract.PreflightBDContext{Backend: "dolt", DoltMode: "server"}),
		OpenBdStore:      func() (Store, error) { return bd, nil },
		OpenNativeStore: func() (Store, error) {
			return nil, fmt.Errorf("open native dolt: %w", skew)
		},
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Store != Store(bd) {
		t.Fatalf("store = %T, want the bd store", result.Store)
	}
	if result.Diagnostic.PreflightGate != BeadsGateSchemaSkew {
		t.Fatalf("gate = %q, want %q", result.Diagnostic.PreflightGate, BeadsGateSchemaSkew)
	}
	if !result.Diagnostic.ExpectedFallback {
		t.Fatal("ExpectedFallback = false, want true for a schema-skew fallback")
	}
	got := logs.String()
	if !strings.Contains(got, "level=DEBUG") || !strings.Contains(got, nativeExpectedFallbackMessage) ||
		strings.Contains(got, "level=INFO") || strings.Contains(got, "level=WARN") {
		t.Fatalf("schema_skew fallback should log %s at DEBUG only, got: %q", nativeExpectedFallbackMessage, got)
	}
}

func TestOpenStoreAtForCityOtherOpenErrorKeepsNativeOpenGate(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	t.Setenv(BDIgnoreSchemaSkewEnv, "")
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        "/city",
		Provider:         "bd",
		PreflightChecker: factoryPreflightChecker("/city", factoryPreflightDoltMetadata(), contract.PreflightBDContext{Backend: "dolt", DoltMode: "server"}),
		OpenBdStore:      func() (Store, error) { return NewMemStore(), nil },
		OpenNativeStore:  func() (Store, error) { return nil, errors.New("dial native: refused") },
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Diagnostic.PreflightGate != "native_open" || result.Diagnostic.ExpectedFallback {
		t.Fatalf("diagnostic = %+v, want gate native_open and not expected", result.Diagnostic)
	}
}

// bd 1.4 on PATH: the bd_series preflight gate FAILs, so the factory never
// attempts the native open and records an expected fallback.
func TestOpenStoreAtForCityBDSeriesFailIsExpectedFallbackWithoutNativeOpen(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	t.Setenv(BDIgnoreSchemaSkewEnv, "")
	var logs bytes.Buffer
	// bd 1.4's own context reports 1.4.0, which version_compat passes as a
	// newer semver-compatible release; only bd_series stands in the way.
	checker := factoryPreflightChecker("/city", factoryPreflightDoltMetadata(), contract.PreflightBDContext{Backend: "dolt", DoltMode: "server", BDVersion: "1.4.0"})
	checker.BeadsLibraryVersion = "v1.3.2"
	checker.BDVersion = func() (string, error) { return "bd version 1.4.0 (Homebrew)", nil }
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        "/city",
		Provider:         "bd",
		Logger:           slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})),
		PreflightChecker: checker,
		OpenBdStore:      func() (Store, error) { return NewMemStore(), nil },
		OpenNativeStore: func() (Store, error) {
			t.Fatal("native open attempted with bd 1.4 on PATH")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Diagnostic.PreflightGate != string(contract.PreflightCheckBDSeries) {
		t.Fatalf("gate = %q, want bd_series", result.Diagnostic.PreflightGate)
	}
	if !result.Diagnostic.ExpectedFallback {
		t.Fatal("ExpectedFallback = false, want true for a bd_series FAIL")
	}
	// One-shot gc commands log at Info and above: an expected fallback prints
	// nothing there.
	if got := logs.String(); strings.Contains(got, "level=WARN") || strings.Contains(got, "level=INFO") {
		t.Fatalf("an expected bd_series fallback should log below INFO, got: %q", got)
	}
}

// A bd_series WARN (bd version unreadable) still falls back, but it is not the
// expected bridge fallback: doctor must keep warning about it.
func TestOpenStoreAtForCityBDSeriesWarnIsNotExpectedFallback(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	t.Setenv(BDIgnoreSchemaSkewEnv, "")
	checker := factoryPreflightChecker("/city", factoryPreflightDoltMetadata(), contract.PreflightBDContext{Backend: "dolt", DoltMode: "server"})
	checker.BDVersion = func() (string, error) { return "bd version dev", nil }
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        "/city",
		Provider:         "bd",
		PreflightChecker: checker,
		OpenBdStore:      func() (Store, error) { return NewMemStore(), nil },
		OpenNativeStore: func() (Store, error) {
			t.Fatal("native open attempted with an unrecognized bd version")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Diagnostic.PreflightGate != string(contract.PreflightCheckBDSeries) || result.Diagnostic.ExpectedFallback {
		t.Fatalf("diagnostic = %+v, want gate bd_series and not expected", result.Diagnostic)
	}
}

func TestIsSchemaSkewErrorMatchesWrappedLibraryError(t *testing.T) {
	if !IsSchemaSkewError(fmt.Errorf("outer: %w", &beadsschema.SchemaSkewError{DBVersion: 74, BinaryVersion: 66})) {
		t.Fatal("IsSchemaSkewError(wrapped SchemaSkewError) = false")
	}
	if IsSchemaSkewError(errors.New("schema version mismatch: database is at v74, binary knows up to v66")) {
		t.Fatal("IsSchemaSkewError matched a plain string error; it must match the typed error only")
	}
}
