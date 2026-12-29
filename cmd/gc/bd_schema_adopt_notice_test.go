package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	beadslib "github.com/steveyegge/beads"
)

const (
	// bdAdoptBootstrapCaveat is gc's caveat for a bd whose adopt body
	// suggests `bd bootstrap`.
	bdAdoptBootstrapCaveat = "bd's suggested `bd bootstrap` re-clone fails on a shared server."
	// bdAdoptPullRoute is gc's own pull route for such a bd.
	bdAdoptPullRoute = "take that migration with `bd dolt pull`"
	// bdAdoptDeferral is gc's line for a bd whose adopt body names the pull.
	bdAdoptDeferral = "Do not migrate or force a migration here: adopt it with the pull bd's message names, run where bd's message says."
)

// bdAdoptJSONRC2ForTest are bd's --json gate blocks for the plain and the
// lossless adopt stop, rendered verbatim by beads v1.5.0-rc.2 (441f485f2fb,
// release/1.5.0): {error: Error(), hint: AgentDirective(),
// remote_migrate_gate: {options: Options()}}. Each suggests `bd bootstrap`
// as an options command.
var bdAdoptJSONRC2ForTest = map[string]string{
	"adopt": `{
  "error": "refusing to migrate a remote-backed database (v74 -\u003e v75): the remote is already migrated — adopt it instead of migrating here (#4259)",
  "hint": "Adopt, do NOT migrate: the remote is already migrated, so migrating here would fork it (#4259). Adoption re-clones and replaces the local database (unpushed local work is lost), so it is a destructive operator decision — surface remote_migrate_gate.options to the operator, do NOT auto-run bd bootstrap.",
  "remote_migrate_gate": {
    "options": [
      {
        "id": "adopt",
        "when": "the remote is already migrated (confirmed by the gate) — adopt it",
        "commands": [
          "bd bootstrap"
        ],
        "risk": "re-clones and replaces the local database; push or export unpushed work first or it is lost"
      }
    ]
  }
}
`,
	"adopt-ff": `{
  "error": "refusing to migrate a remote-backed database (v74 -\u003e v75): the remote is already migrated and this clone can fast-forward to it losslessly — adopt instead of migrating here (#4259)",
  "hint": "Adopt, do NOT migrate: the remote is already migrated, and this clone's local history is a strict ancestor of the remote's with a clean working set, so adopting is loss-free (no unpushed commits, no uncommitted changes discarded) — unlike a typical adopt. Still surface remote_migrate_gate.options to the operator rather than auto-running bd bootstrap; the current adopt mechanism is unchanged until an automatic fast-forward lands (#4259 follow-up).",
  "remote_migrate_gate": {
    "options": [
      {
        "id": "adopt-fast-forward",
        "when": "the remote is already migrated and this clone can fast-forward to it losslessly (no unpushed commits, clean working set)",
        "commands": [
          "bd bootstrap"
        ],
        "risk": "none — this clone's local history is a strict ancestor of the remote's, so nothing local is discarded"
      }
    ]
  }
}
`,
}

// bdAdoptJSONForTest is bd's --json gate block for g, as bd prints it.
func bdAdoptJSONForTest(t *testing.T, g *beadslib.RemoteMigrateGateError) string {
	t.Helper()
	type option struct {
		ID       string   `json:"id"`
		When     string   `json:"when"`
		Commands []string `json:"commands"`
		Risk     string   `json:"risk"`
	}
	var opts []option
	for _, o := range g.Options() {
		opts = append(opts, option{o.ID, o.When, o.Commands, o.Risk})
	}
	js, err := json.MarshalIndent(map[string]any{"error": g.Error(), "hint": g.AgentDirective(), "remote_migrate_gate": map[string]any{"options": opts}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(js) + "\n"
}

// bdAdoptGatesForTest are the linked library's (beads 1.5.0-rc.3) adopt
// stops: the plain adopt, the lossless adopt that this bd's pull takes, and
// the lossless adopt that needs the older release's pull, each direct and
// proxied, with remote sync on and off (dolt.local-only).
func bdAdoptGatesForTest() map[string]*beadslib.RemoteMigrateGateError {
	out := map[string]*beadslib.RemoteMigrateGateError{}
	for _, d := range []struct {
		name, decision string
		pullFF         bool
	}{
		{"adopt", "adopt", false},
		{"adopt-ff older release", "adopt-ff", false},
		{"adopt-ff by pull", "adopt-ff", true},
	} {
		for _, proxied := range []bool{false, true} {
			for _, localOnly := range []bool{false, true} {
				g := bdGateForTest(d.decision, "")
				g.PullFastForwards, g.Proxied, g.RemoteSyncDisabled = d.pullFF, proxied, localOnly
				name := d.name
				if proxied {
					name += " proxied"
				}
				if localOnly {
					name += " local-only"
				}
				out[name] = g
			}
		}
	}
	return out
}

// TestBdAdoptNoticeFollowsTheRemedyBdNames pins gc's line for an adopt
// stop on the remedy bd's own message names. From beads 1.5.0-rc.3
// (beads#9033) bd names the pull that adopts the migration, and gc defers to
// it; a bd whose message still suggests `bd bootstrap` (the 1.4.x pins and
// 1.5.0-rc.2) gets gc's pull route and the caveat that the re-clone fails on
// a shared server. Only a suggested-command line counts: rc.3's agent
// directive mentions bootstrap to warn against it.
func TestBdAdoptNoticeFollowsTheRemedyBdNames(t *testing.T) {
	cityPath := t.TempDir()
	city := bdSchemaCity{path: cityPath}
	direct := bdSchemaScope{label: "city", root: cityPath}
	proxied := bdSchemaScope{label: "city", root: cityPath, proxied: true}

	deferred := func(t *testing.T, what, line string) {
		t.Helper()
		if !strings.Contains(line, bdAdoptDeferral) || strings.Contains(line, bdAdoptBootstrapCaveat) || strings.Contains(line, bdAdoptPullRoute) {
			t.Errorf("%s: gc's line must defer to the pull bd names, without the bootstrap caveat or gc's own pull route:\n%s", what, line)
		}
	}
	caveated := func(t *testing.T, what, line string) {
		t.Helper()
		if strings.Contains(line, bdAdoptDeferral) || !strings.Contains(line, bdAdoptBootstrapCaveat) || !strings.Contains(line, bdAdoptPullRoute) {
			t.Errorf("%s: gc's line must name the pull and keep the bootstrap caveat:\n%s", what, line)
		}
	}

	t.Run("rc.3 names the pull", func(t *testing.T) {
		mentions := 0
		for name, g := range bdAdoptGatesForTest() {
			body := g.UserMessage()
			directive := g.AgentDirective()
			if strings.Contains(directive, "bd bootstrap") {
				mentions++
			}
			for _, tc := range []struct{ what, text string }{
				{name, "Warning: " + body},
				{name + " with the agent directive", "Warning: " + body + "\n  " + directive + "\n"},
				{name + " --json", bdAdoptJSONForTest(t, g)},
			} {
				r := parseBdSchemaRefusal(tc.text)
				if r == nil || r.kind != bdRefusalAdopt {
					t.Fatalf("%s: not read as an adopt stop: %+v", tc.what, r)
				}
				if bdRecommendsBootstrap(r.text) {
					t.Fatalf("%s: rc.3's body read as suggesting `bd bootstrap`:\n%s", tc.what, r.text)
				}
				for _, scope := range []bdSchemaScope{direct, proxied} {
					deferred(t, tc.what, r.notice(city, scope, ""))
				}
				err := withBdSchemaRefusalRemediation(cityPath, cityPath, errors.New("provider-owned beads start: "+tc.text))
				deferred(t, tc.what+" (remediation)", err.Error())
			}
		}
		if mentions == 0 {
			t.Fatal("no rc.3 agent directive mentions `bd bootstrap`; the directive cases no longer exercise a mention that is not a suggestion")
		}
	})

	t.Run("rc.2 suggests bd bootstrap", func(t *testing.T) {
		n := 0
		for _, f := range bdRC2Renderings {
			if f.want != bdRefusalAdopt {
				continue
			}
			n++
			r := parseBdSchemaRefusal("Warning: " + f.text)
			if r == nil || r.kind != bdRefusalAdopt || !bdRecommendsBootstrap(r.text) {
				t.Fatalf("%s: rc.2's adopt body not read as suggesting `bd bootstrap`: %+v", f.name, r)
			}
			for _, scope := range []bdSchemaScope{direct, proxied} {
				caveated(t, f.name, r.notice(city, scope, ""))
			}
			if !strings.Contains(r.notice(city, proxied, ""), "on the server host, from a workspace with direct access to the database") {
				t.Errorf("%s: a proxied scope's line must say where the pull runs", f.name)
			}
			err := withBdSchemaRefusalRemediation(cityPath, cityPath, errors.New("Error: "+f.text))
			caveated(t, f.name+" (remediation)", err.Error())
		}
		if n != 4 {
			t.Fatalf("%d rc.2 adopt renderings, want 4", n)
		}
		for name, js := range bdAdoptJSONRC2ForTest {
			r := parseBdSchemaRefusal(js)
			if r == nil || r.kind != bdRefusalAdopt || !bdRecommendsBootstrap(r.text) {
				t.Fatalf("%s --json: rc.2's gate block not read as an adopt stop suggesting `bd bootstrap`: %+v", name, r)
			}
			caveated(t, name+" --json", r.notice(city, direct, ""))
			err := withBdSchemaRefusalRemediation(cityPath, cityPath, errors.New("provider-owned beads start: "+js))
			caveated(t, name+" --json (remediation)", err.Error())
		}
	})

	// A lossless adopt whose remote is not at this bd's schema: the clone can
	// fast-forward, but bd says this bd's pull stops on the same refusal and
	// names the older release's pull. gc's own line is exactly the deferral,
	// and never claims a fast-forward or this bd's pull.
	t.Run("rc.3 lossless adopt by the older release", func(t *testing.T) {
		for _, f := range []struct {
			name             string
			proxied, localOK bool
		}{
			{"direct", false, false},
			{"local-only", false, true},
			{"proxied", true, false},
		} {
			g := bdGateForTest("adopt-ff", "")
			g.PullFastForwards, g.Proxied, g.RemoteSyncDisabled = false, f.proxied, f.localOK
			body := g.UserMessage()
			if !strings.Contains(body, "<older bd> dolt pull\n") || strings.Contains(body, "  bd dolt pull\n") {
				t.Fatalf("%s: rc.3's lossless adopt no longer names the older release's pull:\n%s", f.name, body)
			}
			scope := direct
			if f.proxied {
				scope = proxied
			}
			r := parseBdSchemaRefusal("Warning: " + body)
			if r == nil || r.kind != bdRefusalAdopt {
				t.Fatalf("%s: not read as an adopt stop: %+v", f.name, r)
			}
			gcLine, _, found := strings.Cut(r.notice(city, scope, ""), " The pinned bd reported")
			if !found {
				t.Fatalf("%s: the notice does not quote bd", f.name)
			}
			head := "bd schema: city database (scope directory " + shellQuotePOSIXPath(cityPath) + ")"
			want := head + ": the pinned bd stopped before migrating it, because another clone already migrated and pushed this database's remote. " + bdAdoptDeferral
			if gcLine != want || strings.Contains(gcLine, "fast-forward") || strings.Contains(gcLine, "`bd dolt pull`") {
				t.Errorf("%s: gc's line = %q, want exactly %q", f.name, gcLine, want)
			}
		}
	})

	t.Run("no bd text", func(t *testing.T) {
		deferred(t, "no bd text", bdSchemaRefusalLine(city, bdSchemaGap{scope: direct}, "", bdRefusalAdopt, ""))
	})
}
