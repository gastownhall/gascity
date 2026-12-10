//go:build integration

package boxchannel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/testutil"
)

func TestSupervisorPreservesChildArgvAndStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
	defer cancel()
	args := []string{"", "雪", "'quoted'", "line\nbreak", "--", "-leading", "$(literal)"}
	var stdout, stderr bytes.Buffer
	code, err := Supervise(ctx, execFixtureArgv(t, "argv", args...), &stdout, &stderr, nil)
	if err != nil || code != 0 {
		t.Fatalf("supervise argv: exit=%d err=%v", code, err)
	}
	var got []string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, args) {
		t.Fatalf("supervised argv = %q, want %q", got, args)
	}
	stdout.Reset()
	stderr.Reset()
	code, err = Supervise(ctx, execFixtureArgv(t, "nonzero"), &stdout, &stderr, nil)
	if err != nil || code != 42 || !bytes.Equal(stdout.Bytes(), []byte{0, 255, 'o'}) || !bytes.Equal(stderr.Bytes(), []byte{128, 0, 'e'}) {
		t.Fatalf("supervised nonzero child: exit=%d err=%v", code, err)
	}
}

func TestSupervisorReportsChildStartFailure(t *testing.T) {
	code, err := Supervise(context.Background(), []string{filepath.Join(t.TempDir(), "missing-child")}, io.Discard, io.Discard, nil)
	if err == nil || code == 0 {
		t.Fatalf("child start failure reported success: exit=%d err=%v", code, err)
	}
}
