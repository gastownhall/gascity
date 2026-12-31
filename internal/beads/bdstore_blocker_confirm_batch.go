package beads

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// errBlockerQueryBatchRefused marks a batched blocker confirmation whose clause
// bd refused as a query (it has no `bd query`, or reads the OR'd clause as an
// invalid expression). blockerStatuses then confirms each blocker on its own.
var errBlockerQueryBatchRefused = errors.New("batched blocker query refused")

// confirmBlockersTogether confirms the blockers ids that bd show did not
// return, in two requests however many there are. One unqualified exact-ID
// query names them all (`id="a" OR id="b" ...`, reaching both tiers on the bd
// versions gc supports), then one wisp-tier query (`ephemeral=true AND (...)`)
// names those it did not return, as each blocker's own two exact queries do.
// A blocker neither returns is absent. A bead-level miss or an empty answer is
// a miss for that query; any other failure is an error for every blocker. bd
// refusing the clause itself is errBlockerQueryBatchRefused.
func (s *BdStore) confirmBlockersTogether(ids []string) (map[string]Bead, error) {
	confirmed := make(map[string]Bead, len(ids))
	rows, err := s.queryBlockers(ids, exactIDsClause(ids), "bd query", false)
	if err != nil {
		return nil, err
	}
	for _, b := range rows {
		confirmed[b.ID] = b
	}
	var rest []string
	for _, id := range ids {
		if _, ok := confirmed[id]; !ok {
			rest = append(rest, id)
		}
	}
	if len(rest) == 0 {
		return confirmed, nil
	}
	rows, err = s.queryBlockers(rest, "ephemeral=true AND ("+exactIDsClause(rest)+")", "bd query (wisp tier)", true)
	if err != nil {
		return nil, err
	}
	for _, b := range rows {
		b.Ephemeral = true
		confirmed[b.ID] = b
	}
	return confirmed, nil
}

// queryBlockers runs one batched confirmation query and returns the rows whose
// ids are among ids. missUnsupported reads a bd without `bd query` as a miss,
// as the single wisp-tier confirmation does.
func (s *BdStore) queryBlockers(ids []string, clause, leg string, missUnsupported bool) ([]Bead, error) {
	out, err := s.runBDTransientRead("query", "--json", clause, "--all", "--limit", "0")
	if err != nil {
		// A refused clause is checked first: it is never a miss.
		switch {
		case isBdInvalidQueryExpression(err, out) || (!missUnsupported && isBdQueryUnsupported(err)):
			return nil, fmt.Errorf("confirming blockers %s: %s: %w: %w", strings.Join(ids, ", "), leg, errBlockerQueryBatchRefused, err)
		case isBdNoIssueMatch(err) || isBdBeadNotFound(err) || (missUnsupported && isBdQueryUnsupported(err)):
			return nil, nil
		}
		return nil, fmt.Errorf("confirming blockers %s: %s: %w", strings.Join(ids, ", "), leg, err)
	}
	issues, parseErr := parseIssuesTolerant(extractJSON(out))
	if parseErr != nil {
		return nil, fmt.Errorf("confirming blockers %s: %s: %w", strings.Join(ids, ", "), leg, parseErr)
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var rows []Bead
	for _, issue := range issues {
		if b := issue.toBead(); want[b.ID] {
			rows = append(rows, b)
		}
	}
	return rows, nil
}

// exactIDsClause ORs an exact `id="<id>"` clause for each of ids. Callers pass
// ids isExactIDQueryable admits, which strconv.Quote leaves unescaped.
func exactIDsClause(ids []string) string {
	clauses := make([]string, len(ids))
	for i, id := range ids {
		clauses[i] = "id=" + strconv.Quote(id)
	}
	return strings.Join(clauses, " OR ")
}

// isBdInvalidQueryExpression reports whether bd refused a query's clause as
// an expression it cannot parse, in its error or its stdout envelope.
func isBdInvalidQueryExpression(err error, out []byte) bool {
	const marker = "invalid query expression"
	return strings.Contains(strings.ToLower(err.Error()), marker) ||
		strings.Contains(strings.ToLower(bdStdoutErrorDetail(out)), marker)
}
