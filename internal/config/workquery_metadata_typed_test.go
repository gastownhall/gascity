package config

import (
	"slices"
	"strings"
	"testing"
)

// `bd --set-metadata` stores number-, boolean- and null-looking values as
// typed JSON, and the server matches them by their text
// (JSON_UNQUOTE(JSON_EXTRACT(...)) = v): a route stored as 42 matches
// --metadata-field gc.routed_to=42. The client-side re-check must admit
// exactly those rows too, or an agent named "42" loses all of its work on a
// store that filters correctly.

// typedRouteCase is an agent whose name bd stores as typed JSON.
type typedRouteCase struct {
	name  string // the agent name, and so the route target
	typed string // the JSON text bd stores for it
}

func typedRouteCases() []typedRouteCase {
	return []typedRouteCase{{"42", "42"}, {"true", "true"}, {"null", "null"}}
}

// honoringTypedBd is a bd that DOES filter: it answers the routed ready read
// for target with readyRows, the routed in_progress list with listRows, and
// every other read with "[]". Updates are logged to $BD_LOG.
func honoringTypedBd(target, readyRows, listRows string) string {
	return `#!/bin/sh
case "$1" in
  ready)
    case "$*" in
      *--assignee*|*gc.run_target*) printf '[]' ;;
      *"gc.routed_to=` + target + ` "*) printf '%s' '` + readyRows + `' ;;
      *) printf '[]' ;;
    esac ;;
  list)
    case "$*" in
      *"gc.routed_to=` + target + ` "*) printf '%s' '` + listRows + `' ;;
      *) printf '[]' ;;
    esac ;;
  update) printf '%s\n' "$*" >> "$BD_LOG" ;;
  *) printf '[]' ;;
esac
`
}

func typedRow(id, status, typed string) string {
	return `{"id":"` + id + `","status":"` + status + `","issue_type":"task","assignee":null,"metadata":{"gc.routed_to":` + typed + `}}`
}

// runGeneratedBoth runs command under sh and, on every platform, under the
// embedded interpreter that runs generated programs on Windows, and hands
// each run's streams to check.
func runGeneratedBoth(t *testing.T, command, bdScript string, check func(t *testing.T, stdout, stderr string)) {
	t.Helper()
	t.Run("sh", func(t *testing.T) {
		stdout, stderr, exit := runShellWithFakeBdCapture(t, command, nil, bdScript)
		if exit != 0 {
			t.Fatalf("exit %d, stderr %q", exit, stderr)
		}
		check(t, stdout, stderr)
	})
	t.Run("genshell", func(t *testing.T) {
		stdout, stderr := runGenshellWithFakeBd(t, command, bdScript, nil)
		check(t, stdout, stderr)
	})
}

func TestGeneratedRecheckAdmitsTypedRouteValuesTheServerMatches(t *testing.T) {
	requireJQ(t)
	for _, tc := range typedRouteCases() {
		t.Run(tc.name, func(t *testing.T) {
			agent := &Agent{Name: tc.name}
			bd := honoringTypedBd(tc.name, mfRows(typedRow("gcg-typed", "open", tc.typed)), mfRows(typedRow("gcg-typed-ip", "in_progress", tc.typed)))
			t.Run("work", func(t *testing.T) {
				runGeneratedBoth(t, agent.EffectiveWorkQueryFor(QueryTopology{}), bd, func(t *testing.T, stdout, stderr string) {
					if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-typed"}) {
						t.Fatalf("work query served %v, want [gcg-typed] (stdout %q, stderr %q)", ids, stdout, stderr)
					}
					if strings.Contains(stderr, WorkQueryFilterWarningPrefix) {
						t.Fatalf("stderr = %q: a correct store's typed row was reported as filtered", stderr)
					}
				})
			})
			t.Run("demand", func(t *testing.T) {
				runGeneratedBoth(t, agent.EffectivePoolDemandQueryFor(QueryTopology{}), bd, func(t *testing.T, stdout, stderr string) {
					if got := strings.TrimSpace(stdout); got != "1" {
						t.Fatalf("pool demand = %q, want 1 (stderr %q)", got, stderr)
					}
				})
			})
			t.Run("on_boot", func(t *testing.T) {
				log := runLifecycleHookCommand(t, agent.EffectiveOnBoot(), bd)
				if !strings.Contains(log, "update gcg-typed-ip --status open") {
					t.Fatalf("on_boot log = %q, want the typed-route bead reopened", log)
				}
			})
		})
	}
}

// A row with no such key, or whose metadata or self is not an object, never
// matches — not even the value "null" — and does not fail the query.
func TestGeneratedRecheckNeverMatchesAMissingKey(t *testing.T) {
	requireJQ(t)
	rows := mfRows(
		`{"id":"gcg-missing","status":"open","assignee":null,"metadata":{}}`,
		`{"id":"gcg-no-metadata","status":"open","assignee":null}`,
		`{"id":"gcg-metadata-string","status":"open","assignee":null,"metadata":"gc.routed_to"}`,
		`"not-a-row"`,
		typedRow("gcg-null", "open", "null"),
	)
	agent := &Agent{Name: "null"}
	runGeneratedBoth(t, agent.EffectiveRoutedPoolQueryFor(QueryTopology{}), mfFakeBdWith(rows), func(t *testing.T, stdout, stderr string) {
		if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-null"}) {
			t.Fatalf("routed tier served %v, want only [gcg-null] (stdout %q, stderr %q)", ids, stdout, stderr)
		}
		if !strings.Contains(stderr, "ignored --metadata-field,--unassigned; 4 rows filtered client-side") {
			t.Fatalf("stderr = %q, want the warning naming both predicates and 4 rows", stderr)
		}
	})
}

// The warning names the predicate the store ignored.
func TestGeneratedRecheckWarningNamesTheIgnoredPredicate(t *testing.T) {
	requireJQ(t)
	for _, tc := range []struct {
		name string
		rows string
		want string
	}{
		{"assignee only", mfRows(mfMine, mfAssigned), "ignored --unassigned; 1 rows filtered client-side"},
		{"metadata only", mfRows(mfMine, mfForeign), "ignored --metadata-field; 1 rows filtered client-side"},
		{"both", mfRows(mfMine, mfForeign, mfAssigned), "ignored --metadata-field,--unassigned; 2 rows filtered client-side"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runGeneratedBoth(t, mfAgent().EffectiveRoutedPoolQueryFor(QueryTopology{}), mfFakeBdWith(tc.rows), func(t *testing.T, stdout, stderr string) {
				if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-mine"}) {
					t.Fatalf("served %v, want [gcg-mine]", ids)
				}
				if !strings.Contains(stderr, tc.want) {
					t.Fatalf("stderr = %q, want %q", stderr, tc.want)
				}
			})
		})
	}
}

// On a store that honors the filter the re-check parses the reader's answer
// but leaves its bytes exactly as printed: it does not re-serialize them.
func TestGeneratedRecheckLeavesACleanAnswerByteIdentical(t *testing.T) {
	requireJQ(t)
	pretty := "[\n  {\n    \"id\": \"gcg-mine\",\n    \"assignee\": \"\",\n    \"metadata\": {\"gc.routed_to\": \"" + mfTarget + "\"}\n  }\n]"
	script := `target="$1"; r=$(bd ready --json); ` +
		readClientFilterScript(poolDemandReadFilter(), "r", QueryTopology{}) +
		`printf "%s" "$r"`
	command := "sh -c '" + singleQuoteEscaped(script) + "' -- " + mfTarget
	runGeneratedBoth(t, command, mfFakeBdWith(pretty), func(t *testing.T, stdout, stderr string) {
		if stdout != pretty {
			t.Fatalf("stdout = %q, want the reader's bytes %q unchanged", stdout, pretty)
		}
		if stderr != "" {
			t.Fatalf("stderr = %q, want nothing", stderr)
		}
	})
}

// mfFakeBdWith is mfFakeBd with its ready answer baked in, for runs that pass
// no environment.
func mfFakeBdWith(rows string) string {
	return strings.Replace(mfFakeBd, `"$MF_READY"`, `'`+rows+`'`, 1)
}
