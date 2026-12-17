package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
	"github.com/gastownhall/gascity/internal/session"
)

type sessionModelDoctorCheck struct {
	cfg      *config.City
	cityPath string
	newStore func(string) (beads.Store, error)
}

func (c *sessionModelDoctorCheck) Name() string { return "session-model" }

func (c *sessionModelDoctorCheck) CanFix() bool { return false }

func (c *sessionModelDoctorCheck) Fix(_ *doctor.CheckContext) error { return nil }

// Run inspects work ownership separately from message beads: mail assignees
// are delivery recipients and may name historical sessions, so message beads
// are skipped. A known session alias or alias history is resolved before an
// owner token is treated as a missing bead ID, and a load failure from either
// coordination-class store is reported rather than ignored.
func (c *sessionModelDoctorCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name(), Status: doctor.StatusOK, Message: "session ownership is consistent"}
	if c == nil || c.newStore == nil {
		return r
	}
	store, err := c.newStore(c.cityPath)
	if err != nil {
		r.Status = doctor.StatusWarning
		r.Message = fmt.Sprintf("session model diagnostics skipped: %v", err)
		return r
	}
	all, err := loadSessionModelDoctorBeads(store, cliSessionStore(store, c.cfg, c.cityPath))
	if err != nil {
		r.Status = doctor.StatusWarning
		r.Message = fmt.Sprintf("session model diagnostics skipped: %v", err)
		return r
	}

	sessionByID := make(map[string]beads.Bead)
	openSessionAlias := make(map[string][]beads.Bead)
	openSessionAliasHistory := make(map[string][]beads.Bead)
	openSessionName := make(map[string][]beads.Bead)
	for _, b := range all {
		if !session.IsSessionBeadOrRepairable(b) {
			continue
		}
		sessionByID[b.ID] = b
		if b.Status == "closed" {
			continue
		}
		if alias := strings.TrimSpace(b.Metadata["alias"]); alias != "" {
			openSessionAlias[alias] = append(openSessionAlias[alias], b)
		}
		for _, alias := range session.AliasHistory(b.Metadata) {
			openSessionAliasHistory[alias] = append(openSessionAliasHistory[alias], b)
		}
		if sn := strings.TrimSpace(b.Metadata["session_name"]); sn != "" {
			openSessionName[sn] = append(openSessionName[sn], b)
		}
	}

	var findings []string
	for _, b := range all {
		if session.IsSessionBeadOrRepairable(b) || beadmail.IsMessageBead(b) || b.Status == "closed" {
			continue
		}
		assignee := strings.TrimSpace(b.Assignee)
		if assignee != "" {
			if owner, ok := sessionByID[assignee]; ok {
				if owner.Status == "closed" {
					findings = append(findings, fmt.Sprintf("closed-bead-owner: %s is assigned to closed session bead %s", b.ID, assignee))
				} else if isRetiredSessionModelOwner(owner) {
					findings = append(findings, fmt.Sprintf("retired-bead-owner: %s is assigned to retired session bead %s", b.ID, assignee))
				}
			} else {
				matches := legacySessionTokenMatches(assignee, openSessionAlias, openSessionName)
				historical := legacySessionTokenMatches(assignee, openSessionAliasHistory, nil)
				switch {
				case len(matches) > 1:
					findings = append(findings, fmt.Sprintf("ambiguous-legacy-session-token: %s assignee %q matches %d open sessions", b.ID, assignee, len(matches)))
				case len(matches) == 1:
					// A known alias or runtime name takes precedence over ID shape.
				case len(historical) > 0:
					findings = append(findings, fmt.Sprintf("historical-alias-owner: %s assignee %q matches retired session alias on %s; update to bead ID/current alias", b.ID, assignee, historical[0].ID))
				case config.FindAgent(c.cfg, assignee) != nil:
					findings = append(findings, fmt.Sprintf("legacy-token-matches-config-only: %s assignee %q matches config but no session", b.ID, assignee))
				case looksLikeSessionBeadID(assignee) || looksLikeConfiguredBeadID(c.cfg, assignee) || looksLikeConfiguredBeadID(c.cfg, strings.Replace(assignee, "-wisp-", "-", 1)):
					findings = append(findings, fmt.Sprintf("missing-bead-owner: %s is assigned to missing session bead %s", b.ID, assignee))
				}
			}
		}
		if routedTo := strings.TrimSpace(b.Metadata[beadmeta.RoutedToMetadataKey]); routedTo != "" {
			cityName := config.EffectiveCityName(c.cfg, "")
			if config.FindAgent(c.cfg, routedTo) == nil {
				if _, ok, _ := resolveNamedSessionSpecForConfigTarget(c.cfg, cityName, routedTo, currentRigContext(c.cfg)); !ok {
					findings = append(findings, fmt.Sprintf("stale-routed-config: %s routes to missing config target %q", b.ID, routedTo))
				}
			}
		}
	}

	cityName := config.EffectiveCityName(c.cfg, "")
	for _, b := range all {
		if b.Status == "closed" || !session.IsSessionBeadOrRepairable(b) {
			continue
		}
		if spec, found, err := findConflictingNamedSessionSpecForBead(c.cfg, cityName, b); err == nil && found {
			findings = append(findings, fmt.Sprintf("configured-named-conflict: session bead %s blocks named session %q", b.ID, spec.Identity))
		}
	}

	if len(findings) == 0 {
		return r
	}
	r.Status = doctor.StatusWarning
	r.Message = fmt.Sprintf("%d session model finding(s)", len(findings))
	r.Details = findings
	return r
}

// loadSessionModelDoctorBeads reads the two halves of the session-ownership
// diagnostic from two coordination classes: the session union comes from
// sessStore (session class) and the open/in-progress work legs from workStore
// (work class). They are the same store until a [beads.classes.sessions]
// relocation splits them, at which point reading both from the work store made
// the session union come back empty and the check report "session ownership is
// consistent" on a city whose session model was broken.
func loadSessionModelDoctorBeads(workStore, sessStore beads.Store) ([]beads.Bead, error) {
	type listStep struct {
		name  string
		query beads.ListQuery
	}
	steps := []listStep{
		{
			name:  "open work",
			query: beads.ListQuery{Status: "open", Sort: beads.SortCreatedAsc},
		},
		{
			name:  "in-progress work",
			query: beads.ListQuery{Status: "in_progress", Sort: beads.SortCreatedAsc},
		},
	}

	seen := make(map[string]bool)
	var all []beads.Bead
	// Doctor's OWN inline copy of the type+label session union (Type=session ∪
	// Label=gc:session, deduped by ID, narrowed to IsSessionBeadOrRepairable, globally
	// re-sorted by CreatedAt) — so this diagnostic no longer calls the policed
	// session.ListAllSessionBeads codec while still holding raw beads (its §5 doctor
	// exemption covers HOLDING raw beads, not calling the codec). A gc:session bead that
	// lost its type after a crash still surfaces via the label leg.
	sessionUnionStart := len(all)
	for _, q := range []beads.ListQuery{
		{Type: session.BeadType, IncludeClosed: true, Sort: beads.SortCreatedAsc},
		{Label: session.LabelSession, IncludeClosed: true, Sort: beads.SortCreatedAsc},
	} {
		items, err := sessStore.List(q)
		if err != nil {
			return nil, fmt.Errorf("session beads: %w", err)
		}
		for _, item := range items {
			if seen[item.ID] || !session.IsSessionBeadOrRepairable(item) {
				continue
			}
			seen[item.ID] = true
			all = append(all, item)
		}
	}
	sessionUnion := all[sessionUnionStart:]
	sort.SliceStable(sessionUnion, func(i, j int) bool {
		return sessionUnion[i].CreatedAt.Before(sessionUnion[j].CreatedAt)
	})
	for _, step := range steps {
		items, err := workStore.List(step.query)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", step.name, err)
		}
		for _, item := range items {
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			all = append(all, item)
		}
	}
	return all, nil
}

func isRetiredSessionModelOwner(b beads.Bead) bool {
	return session.LifecycleIdentityReleased(b.Status, b.Metadata)
}

func looksLikeSessionBeadID(s string) bool {
	// Qualified identities are aliases, never bead IDs or runtime names.
	if strings.Contains(s, "/") {
		return false
	}
	// Retain older session ID shapes, including long or hyphenated suffixes.
	return looksLikeBeadID(s) || looksLikeBeadID(strings.Replace(s, "-wisp-", "-", 1)) || (isBeadIDCandidate(s) &&
		(strings.HasPrefix(s, "gc-") || strings.HasPrefix(s, "bd-") || strings.HasPrefix(s, "mc-")))
}

func legacySessionTokenMatches(token string, byAlias, bySessionName map[string][]beads.Bead) []beads.Bead {
	seen := make(map[string]bool)
	var out []beads.Bead
	for _, b := range byAlias[token] {
		if !seen[b.ID] {
			out = append(out, b)
			seen[b.ID] = true
		}
	}
	for _, b := range bySessionName[token] {
		if !seen[b.ID] {
			out = append(out, b)
			seen[b.ID] = true
		}
	}
	return out
}
