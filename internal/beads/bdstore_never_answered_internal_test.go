package beads

import (
	"errors"
	"fmt"
	"testing"
)

// TestBdRequestNeverAnsweredIsNotAMiss: a request that never got an answer
// about the bead (a credential helper that is missing or failed, an
// unreachable server, a refused key) is not a miss in either door, though
// its text says "not found"; a real miss still is.
func TestBdRequestNeverAnsweredIsNotAMiss(t *testing.T) {
	never := map[string]string{
		"helper-missing-dash": "resolving tst-a: authorizing the request to bd serve at https://store.example.test: credential command failed: exit status 127: sh: 1: gc-token-helper: not found",
		"helper-missing-bash": "resolving tst-a: authorizing the request to bd serve at https://store.example.test: credential command failed: exit status 127: sh: gc-token-helper: command not found",
		"helper-refresh-err":  "resolving tst-a: refreshing the credential for bd serve at https://store.example.test: credential command failed: exit status 1: error: session not found",
		"connect":             "resolving tst-a: cannot reach bd serve at https://store.example.test: dial tcp: lookup store.example.test: no such host",
		"dolt-cred-cmd":       "opening store: credential command failed: exit status 127: sh: 1: gc-dolt-cred: not found",
		"refused-401":         "show: bd serve at https://store.example.test answered 401 unauthenticated: api key not found",
		"refused-401-suffix":  "show: bd serve at https://store.example.test answered 401 unauthenticated: api key: not found",
	}
	for name, msg := range never {
		env := fmt.Sprintf(`{"error":%q,"schema_version":1}`, msg)
		e := classifyForTest(t, "bd", []byte(env+"\n"), "")
		if isBdNotFound(e) || isBdBeadNotFound(e) {
			t.Errorf("%s: isBdNotFound=%v isBdBeadNotFound=%v, want false", name, isBdNotFound(e), isBdBeadNotFound(e))
		}
		calls := 0
		s := NewBdStore("/city", refusingDepListRunner(t, env, "", &calls))
		if _, err := s.DepList("tst-a", "down"); err == nil {
			t.Errorf("%s: DepList(single) err = nil, want the failure", name)
		}
		if _, err := s.ChildrenOfAny([]string{"tst-a"}); err == nil {
			t.Errorf("%s: ChildrenOfAny(single) err = nil, want the failure", name)
		}
		if got := nativeStoreError("tst-a", errors.New(msg)); errors.Is(got, ErrNotFound) {
			t.Errorf("%s: nativeStoreError is ErrNotFound, want the failure", name)
		}
	}
	miss := `no issue found matching "tst-a"`
	e := classifyForTest(t, "bd", []byte(fmt.Sprintf(`{"error":%q,"schema_version":1}`, miss)+"\n"), "")
	if !isBdNotFound(e) || !isBdBeadNotFound(e) {
		t.Errorf("real 404: isBdNotFound=%v isBdBeadNotFound=%v, want true", isBdNotFound(e), isBdBeadNotFound(e))
	}
	if got := nativeStoreError("tst-a", errors.New("show: not found")); !errors.Is(got, ErrNotFound) {
		t.Errorf("raw native miss no longer ErrNotFound")
	}
}
