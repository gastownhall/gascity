package git

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCheckJunctionSafeVersion(t *testing.T) {
	for _, tc := range []struct {
		output  string
		wantErr string // empty means accepted
	}{
		{"git version 2.53.0.windows.4\n", "found Git 2.53.0.windows.4"},
		{"git version 2.9.0\n", "found Git 2.9.0"},
		{"git version 1.99.0\n", "found Git 1.99.0"},
		{"git version 2.54.0-rc1.windows.1\n", "found Git 2.54.0-rc1.windows.1"},
		{"git version 2.54.0.rc1.windows.1\n", "found Git 2.54.0.rc1.windows.1"},
		{"", "unknown"},
		{"git version \n", "unknown"},
		{"garbage", "unknown"},
		{"git version garbage\n", "unknown"},
		{"git version 2.54\n", "unknown"},
		{"git version 99999999999999999999.0.0\n", "unknown"},
		{"git version 2.54.0.windows.1\n", ""},
		{"git version 2.54.0\r\n", ""},
		{"git version 2.54.0 (Vendor Git-1)\n", ""},
		{"git version 2.55.1.windows.2\n", ""},
		{"git version 2.100.0\n", ""},
		{"git version 3.0.0\n", ""},
	} {
		err := checkJunctionSafeVersion(tc.output)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("%q refused: %v", tc.output, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%q: error = %v, want %q", tc.output, err, tc.wantErr)
		}
	}
}

func TestCheckWorktreeRemoveKeepsJunctionTargetsFailsClosed(t *testing.T) {
	check := func(t *testing.T, ctx context.Context) error {
		t.Helper()
		err := CheckWorktreeRemoveKeepsJunctionTargets(ctx)
		if err == nil {
			t.Fatal("accepted a git whose version is unknown")
		}
		for _, want := range []string{"unknown", "deletes the files behind a directory junction", "Git for Windows 2.54.0 or later", "Developer Mode", "elevated"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q is missing %q", err, want)
			}
		}
		return err
	}
	t.Run("missing git", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		check(t, context.Background()) //nolint:errcheck // asserted inside
	})
	t.Run("done context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := check(t, ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})
}
