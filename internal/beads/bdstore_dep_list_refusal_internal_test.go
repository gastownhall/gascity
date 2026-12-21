package beads

import (
	"errors"
	"strings"
	"testing"
)

// The fixtures model a multi-id `bd dep list --json` that a hosted store
// refused part way through: bd warned on stderr about the ids it skipped
// before the refusal, then exited 1 with the refusal as its stdout envelope.
const (
	depListSkipWarnings = "Warning: resolving tst-gone: no issue found matching \"tst-gone\" (skipped)\n" +
		"Warning: resolving tst-old: no issue found matching \"tst-old\" (skipped)\n"
	depListRefused401   = `{"error":"resolving tst-b: bd serve at https://store.example.test answered 401 INVALID_TOKEN: token expired","schema_version":1}`
	depListRefused429   = `{"error":"resolving tst-b: bd serve at https://store.example.test answered 429 RATE_LIMITED: slow down","schema_version":1}`
	depListRefused503   = `{"error":"resolving tst-b: bd serve at https://store.example.test answered 503 DB_UNAVAILABLE: try again","schema_version":1}`
	depListUnreachable  = `{"error":"resolving tst-b: cannot reach bd serve at https://store.example.test: dial tcp: lookup store.example.test: no such host","schema_version":1}`
	depListHelperFailed = `{"error":"resolving tst-b: authorizing the request to bd serve at https://store.example.test: credential command failed: exit status 1","schema_version":1}`
	depListMalformed    = `{"error":"resolving tst-b: bd serve at https://store.example.test answered 400 BAD_REQUEST: malformed id","schema_version":1}`
)

// refusingDepListRunner answers every `bd dep list` the way the bd exec runner
// would after bd exited 1 with envelope on stdout and stderr on stderr, and
// counts the calls.
func refusingDepListRunner(t *testing.T, envelope, stderr string, calls *int) CommandRunner {
	t.Helper()
	return func(_, _ string, args ...string) ([]byte, error) {
		if len(args) < 2 || args[0] != "dep" || args[1] != "list" {
			t.Fatalf("unexpected bd %v", args)
		}
		*calls++
		out := []byte(envelope + "\n")
		return out, classifyForTest(t, "bd", out, stderr)
	}
}

// TestBdFailureDetailLeadsWithTheStdoutEnvelopeOverSkipWarnings: the envelope
// says why bd failed; the skip warnings only say what happened before. The
// detail leads with the envelope and keeps the warnings after it.
func TestBdFailureDetailLeadsWithTheStdoutEnvelopeOverSkipWarnings(t *testing.T) {
	err := classifyForTest(t, "bd", []byte(depListRefused429+"\n"), depListSkipWarnings)

	first, rest, _ := strings.Cut(err.Error(), "\n")
	if !strings.Contains(first, "answered 429 RATE_LIMITED") {
		t.Fatalf("first line of the wrapped error = %q, want the stdout envelope", first)
	}
	if strings.Count(rest, "(skipped)") != 2 {
		t.Fatalf("the skip warnings must follow the envelope, not be dropped: %v", err)
	}
}

// TestBdFailureDetailDoesNotRepeatAnEnvelopeStderrAlreadyHolds: a bd that
// writes the same error to both streams composes the stderr detail alone.
func TestBdFailureDetailDoesNotRepeatAnEnvelopeStderrAlreadyHolds(t *testing.T) {
	err := classifyForTest(t, "bd", []byte(`{"error":"database is locked"}`), "Error: database is locked\n")
	if want := "exit status 1: Error: database is locked"; err.Error() != want {
		t.Fatalf("wrapped error = %q, want %q", err.Error(), want)
	}
}

// TestBdStoreDepListBatchFailureIsNeverAnEmptyAnswer pins that a failed
// multi-id dep list is an error even when its text carries bd's not-found
// skip warnings: an empty map would tell every caller that no anchor has an
// edge, dropping close-order blockers.
func TestBdStoreDepListBatchFailureIsNeverAnEmptyAnswer(t *testing.T) {
	cases := []struct {
		name     string
		envelope string
		refused  bool
	}{
		{"401", depListRefused401, true},
		{"429", depListRefused429, true},
		{"503", depListRefused503, true},
		{"unreachable", depListUnreachable, true},
		{"credential command", depListHelperFailed, true},
		{"400", depListMalformed, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := NewBdStore("/city", refusingDepListRunner(t, tc.envelope, depListSkipWarnings, &calls))
			got, err := s.DepListBatch([]string{"tst-gone", "tst-old", "tst-b"})
			if err == nil {
				t.Fatalf("DepListBatch = %v, nil; want the refusal as an error", got)
			}
			if got != nil {
				t.Fatalf("DepListBatch map = %v, want nil beside the error", got)
			}
			if errors.Is(err, ErrDepListBatchRefused) != tc.refused {
				t.Fatalf("errors.Is(err, ErrDepListBatchRefused) = %v, want %v: %v", !tc.refused, tc.refused, err)
			}
			if errors.Is(err, ErrDepListBatchUnsupported) {
				t.Fatalf("a refusal must not read as an unsupported batch: %v", err)
			}
			if calls != 1 {
				t.Fatalf("dep list calls = %d, want 1 (a refusal is not retried here)", calls)
			}
		})
	}
}

// TestBdStoreDepListBatchUnsupportedInsideA5xxKeepsTheFallback: a backend
// that does not implement the batched read may say so inside a server error.
// That answer is unsupported, not a refused request, so callers still take
// their per-anchor fallback.
func TestBdStoreDepListBatchUnsupportedInsideA5xxKeepsTheFallback(t *testing.T) {
	calls := 0
	envelope := `{"error":"list: bd serve at https://store.example.test answered 500 INTERNAL: dependency relations not supported by this backend","schema_version":1}`
	s := NewBdStore("/city", refusingDepListRunner(t, envelope, "", &calls))
	_, err := s.DepListBatch([]string{"tst-a", "tst-b"})
	if !errors.Is(err, ErrDepListBatchUnsupported) {
		t.Fatalf("err = %v, want ErrDepListBatchUnsupported", err)
	}
	if errors.Is(err, ErrDepListBatchRefused) {
		t.Fatalf("an unsupported batch must not read as refused: %v", err)
	}
}

// TestBdStoreChildrenOfAnyRefusalIsAnError: with several parents the failure
// is the request's, not a missing parent's, so it is reported rather than
// read as "no children" (which would cut the walk short).
func TestBdStoreChildrenOfAnyRefusalIsAnError(t *testing.T) {
	calls := 0
	s := NewBdStore("/city", refusingDepListRunner(t, depListRefused401, depListSkipWarnings, &calls))
	children, err := s.ChildrenOfAny([]string{"tst-gone", "tst-old", "tst-b"})
	if err == nil {
		t.Fatalf("ChildrenOfAny = %v, nil; want the refusal as an error", children)
	}
	first, _, _ := strings.Cut(err.Error(), "\n")
	if !strings.Contains(first, "answered 401") {
		t.Fatalf("first line of the error = %q, want the refusal, not a skip warning", first)
	}
}

// TestBdStoreChildrenOfAnySingleMissingParentHasNoChildren keeps the one
// not-found answer that is real: a lone parent bd cannot resolve.
func TestBdStoreChildrenOfAnySingleMissingParentHasNoChildren(t *testing.T) {
	calls := 0
	envelope := `{"error":"resolving tst-gone: no issue found matching \"tst-gone\"","schema_version":1}`
	s := NewBdStore("/city", refusingDepListRunner(t, envelope, "", &calls))
	children, err := s.ChildrenOfAny([]string{"tst-gone"})
	if err != nil || children != nil {
		t.Fatalf("ChildrenOfAny = (%v, %v), want (nil, nil) for a lone missing parent", children, err)
	}
}

func TestIsBdRequestRefusal(t *testing.T) {
	cases := map[string]bool{
		"exit status 1: list: bd serve at https://x.test answered 401 INVALID_TOKEN: expired": true,
		"exit status 1: list: bd serve at https://x.test answered 403 FORBIDDEN":              true,
		"exit status 1: list: bd serve at https://x.test answered 407":                        true,
		"exit status 1: list: bd serve at https://x.test answered 429 RATE_LIMITED: slow":     true,
		"exit status 1: 429 Too Many Requests":                                                true,
		"exit status 1: list: RATE_LIMITED: subject over its request rate":                    true,
		"exit status 1: list: bd serve at https://x.test answered 503 DB_UNAVAILABLE":         true,
		"exit status 1: list: bd serve at https://x.test answered 400 BAD_REQUEST":            false,
		"exit status 1: list: bd serve at https://x.test answered 404 NOT_FOUND":              false,
		"exit status 1: no issue found matching \"tst-1\"":                                    false,
		"exit status 1: tst-5000 not found":                                                   false,
		"exit status 1: dial tcp 127.0.0.1:1: connection refused":                             false,
	}
	// The rest of bd's batch stop set: any 5xx, a store that could not be
	// reached, a credential command that failed, and a canceled or expired
	// command, under either server label bd's wire client uses.
	for _, msg := range []string{
		"list: bd serve at https://x.test answered 500",
		"list: BDP service at https://x.test answered 502 BAD_GATEWAY",
		"list: cannot reach bd serve at https://x.test: connection refused",
		"list: cannot reach BDP service at https://x.test: i/o timeout",
		"list: authorizing the request to bd serve at https://x.test: helper exited",
		"list: refreshing the credential for bd serve at https://x.test: helper exited",
		"list: refreshing the credential for the BDP service at https://x.test: helper exited",
		"opening store: credential command failed: exit status 127",
		"resolving: context canceled",
		"resolving: context deadline exceeded",
	} {
		cases["exit status 1: "+msg] = true
	}
	for msg, want := range cases {
		if got := isBdRequestRefusal(errors.New(msg)); got != want {
			t.Errorf("isBdRequestRefusal(%q) = %v, want %v", msg, got, want)
		}
	}
}

// TestBdStoreDepListBatchRefusalBehindTheOtelNag: the BD_OTEL_* deprecation
// nag is a "warning:" line too, so a refusal it precedes, alongside the skip
// warnings, still leads the detail and still reads as a refusal.
func TestBdStoreDepListBatchRefusalBehindTheOtelNag(t *testing.T) {
	calls := 0
	s := NewBdStore("/city", refusingDepListRunner(t, depListRefused429, bdOtelDeprecationWarning+"\n"+depListSkipWarnings, &calls))
	_, err := s.DepListBatch([]string{"tst-a", "tst-b"})
	if !errors.Is(err, ErrDepListBatchRefused) {
		t.Fatalf("err = %v, want ErrDepListBatchRefused", err)
	}
}

// TestBdStoreGetDoesNotTurnAFailedShowIntoAMiss: the envelope leads the
// detail only when stderr holds nothing but warnings. `bd show --json` on a
// lookup that failed writes "Error fetching <id>: <err>" to stderr and its
// constant "no issues found matching the provided IDs" envelope to stdout.
// That envelope cannot tell a missing bead from a failed lookup, so Get must
// not report ErrNotFound on it, and must still run the exact-ID query that
// here finds the bead. The causes cover a plain failure and a malformed row
// as well as a store that answered 503, so the test does not lean on any
// request-failure classification to catch a Get that reads the envelope.
func TestBdStoreGetDoesNotTurnAFailedShowIntoAMiss(t *testing.T) {
	causes := []string{
		"show: boom",
		"show: invalid issue row: missing title",
		"show: bd serve at https://store.example.test answered 503 DB_UNAVAILABLE: try again",
	}
	for _, cause := range causes {
		for _, id := range []string{"tst-abc", "tst-abc.1"} {
			checkGetDoesNotTurnAFailedShowIntoAMiss(t, id, cause)
		}
	}
}

func checkGetDoesNotTurnAFailedShowIntoAMiss(t *testing.T, id, cause string) {
	t.Helper()
	confirmed := false
	runner := func(_, _ string, args ...string) ([]byte, error) {
		full := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(full, "show --json"):
			out := []byte(`{"error":"no issues found matching the provided IDs","hint":"some IDs may reference deleted/purged records"}` + "\n")
			return out, classifyForTest(t, "bd", out, "Error fetching "+id+": "+cause+"\n")
		case strings.HasPrefix(full, "query --json ephemeral=true"):
			return []byte("[]\n"), nil
		case strings.HasPrefix(full, "query --json id="):
			confirmed = true
			return []byte(`[{"id":"` + id + `","title":"t","status":"open","issue_type":"task"}]` + "\n"), nil
		}
		t.Fatalf("unexpected bd %s", full)
		return nil, nil
	}
	_, err := NewBdStore("/city", runner).Get(id)
	if errors.Is(err, ErrNotFound) {
		t.Errorf("Get(%q) = ErrNotFound for a bead whose show failed with %q: %v", id, cause, err)
	}
	if !confirmed {
		t.Errorf("Get(%q) skipped the exact-ID confirmation query after %q", id, cause)
	}
}
