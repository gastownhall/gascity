//go:build unix

package gastown_test

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func retainNumber(t *testing.T, plan map[string]any, key string, want int64) {
	t.Helper()
	if got, ok := plan[key].(float64); !ok || got != float64(want) {
		t.Errorf("plan %s=%v, want JSON number%d", key, plan[key], want)
	}
}

func retainOneDiagnostic(t *testing.T, result retainResult) {
	t.Helper()
	if len(strings.Split(strings.TrimSpace(result.stderr), "\n")) != 1 {
		t.Errorf("expected one diagnostic line, got%q", result.stderr)
	}
}

func (f *retainHistoryFixture) withoutDependency(t *testing.T, missing string) {
	t.Helper()
	bin := t.TempDir()
	for _, program := range []string{"bash", "git", "jq", "python3", "date", "awk", "sort", "dirname", "readlink", "realpath", "cat", "head", "sed", "tr", "wc"} {
		if program == missing {
			continue
		}
		path, err := exec.LookPath(program)
		if err != nil {
			// realpath is not an exporter dependency on every Unix platform.
			if program == "realpath" {
				continue
			}
			t.Fatal(err)
		}
		if program == "git" {
			path = filepath.Join(f.bin, "git")
		}
		if err := os.Symlink(path, filepath.Join(bin, program)); err != nil {
			t.Fatal(err)
		}
	}
	f.env["PATH"] = bin
}

func TestJsonlArchiveRetainPlanKnobValidation(t *testing.T) {
	for _, value := range []string{"unset", "", "0", "000"} {
		t.Run("disabled-"+value, func(t *testing.T) {
			f := newDueRetainHistory(t)
			f.env["GC_JSONL_LOCAL_HISTORY_DAYS"] = value
			if value == "unset" {
				f.unset = []string{"GC_JSONL_LOCAL_HISTORY_DAYS"}
			}
			f.plan(t, "disabled", "days-zero")
			if len(f.calls(t)) != 0 {
				t.Error("disabled planner invoked Git")
			}
		})
	}
	t.Run("invalid-days-flag", func(t *testing.T) {
		f := newDueRetainHistory(t)
		r := f.invoke(t, "--days", "abc")
		if r.code != 2 || strings.TrimSpace(r.stdout) != "" || len(r.calls) != 0 || (!strings.Contains(r.stderr, "--days") && !strings.Contains(r.stderr, "GC_JSONL_LOCAL_HISTORY_DAYS")) {
			t.Error("invalid DAYS flag must name the flag or corresponding knob before any Git command")
		}
		retainOneDiagnostic(t, r)
	})
	for _, value := range []string{"abc", "-1", "+7", " 7", "7 ", "7.5", "99999999999999999999", "36501"} {
		t.Run("invalid-"+value, func(t *testing.T) {
			f := newDueRetainHistory(t)
			f.env["GC_JSONL_LOCAL_HISTORY_DAYS"] = value
			r := f.usageError(t, "GC_JSONL_LOCAL_HISTORY_DAYS")
			retainOneDiagnostic(t, r)
			if value == "36501" && !strings.Contains(r.stderr, "36500") {
				t.Error("range error must name the supported upper bound")
			}
		})
	}
	t.Run("supported-upper-bound", func(t *testing.T) {
		f := newDueRetainHistory(t)
		p := f.plan(t, "not-due", "history-inside-window", "--days", "36500")
		retainNumber(t, p, "days", 36500)
		retainNumber(t, p, "cutoff_epoch", f.now-36500*retainDay)
	})
	t.Run("flags-override-environment-and-base-ten", func(t *testing.T) {
		f := newDueRetainHistory(t)
		f.env["GC_JSONL_LOCAL_HISTORY_DAYS"], f.env["GC_JSONL_LOCAL_HISTORY_SEAL"] = "abc", "relative"
		f.env["GC_JSONL_ARCHIVE_REPO"], f.env["GC_JSONL_ARCHIVE_BRANCH"], f.env["GC_PACK_STATE_DIR"] = "missing", "wrong", ""
		p := f.plan(t, "planned", "due", "--archive", f.repo, "--branch", "main", "--state-file", f.state, "--days", "08", "--seal", "none")
		retainNumber(t, p, "days", 8)
		retainNumber(t, p, "cutoff_epoch", f.now-8*retainDay)
	})
	t.Run("missing-seal", func(t *testing.T) {
		f := newDueRetainHistory(t)
		f.env["GC_JSONL_LOCAL_HISTORY_SEAL"] = ""
		retainOneDiagnostic(t, f.usageError(t, "GC_JSONL_LOCAL_HISTORY_SEAL must be set when GC_JSONL_LOCAL_HISTORY_DAYS is greater than 0"))
		retainOneDiagnostic(t, f.usageError(t, "--seal", "--seal", ""))
		f.unset = []string{"GC_JSONL_LOCAL_HISTORY_SEAL"}
		retainOneDiagnostic(t, f.usageError(t, "GC_JSONL_LOCAL_HISTORY_SEAL"))
	})
	t.Run("relative-seal", func(t *testing.T) {
		f := newDueRetainHistory(t)
		retainOneDiagnostic(t, f.usageError(t, "absolute", "--seal", "relative/path"))
	})
	t.Run("unknown-flag", func(t *testing.T) { newDueRetainHistory(t).usageError(t, "--no-such-flag", "--no-such-flag") })
	for _, flag := range []string{"--archive", "--branch", "--state-file", "--days", "--seal"} {
		t.Run("missing-value-"+flag, func(t *testing.T) { newDueRetainHistory(t).usageError(t, flag, flag) })
	}
	t.Run("no-state-source", func(t *testing.T) {
		f := newDueRetainHistory(t)
		f.env["GC_PACK_STATE_DIR"] = ""
		f.usageError(t, "state")
	})
	t.Run("archive-defaults-to-pack-state", func(t *testing.T) {
		f := newDueRetainHistory(t)
		destination := filepath.Join(f.stateDir, "jsonl-archive")
		if err := os.Rename(f.repo, destination); err != nil {
			t.Fatal(err)
		}
		f.repo, f.env["GC_JSONL_ARCHIVE_REPO"] = destination, ""
		f.plan(t, "planned", "due")
	})
	t.Run("branch-defaults-to-attached-head", func(t *testing.T) {
		f := newDueRetainHistory(t)
		f.git(t, 0, "", "-C", f.repo, "branch", "-m", "attached-fixture")
		f.env["GC_JSONL_ARCHIVE_BRANCH"] = ""
		f.plan(t, "planned", "due")
	})
	t.Run("explicit-state-overrides-pack-state", func(t *testing.T) {
		f := newDueRetainHistory(t)
		f.writeState(t, "", `{"pending_spike_alerts":{"db":{}}}`)
		path := filepath.Join(f.stateDir, "explicit state.json")
		retainWrite(t, path, `{}`)
		f.plan(t, "planned", "due", "--state-file", path)
	})
}

func TestJsonlArchiveRetainPlanValidationPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, days, seal, want string
		args                   []string
	}{
		{"zero-resolves-nothing", "0", "relative", "", []string{"--archive", "/nonexistent/retention-fixture", "--branch", "bad", "--seal", "relative"}},
		{"invalid-days-before-archive", "abc", "", "GC_JSONL_LOCAL_HISTORY_DAYS", nil},
		{"seal-before-archive", "7", "", "GC_JSONL_LOCAL_HISTORY_SEAL", nil},
		{"archive-before-state", "7", "none", "archive", nil},
		{"unknown-before-zero", "0", "", "--no-such-flag", []string{"--no-such-flag"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDueRetainHistory(t)
			f.env["GC_JSONL_LOCAL_HISTORY_DAYS"], f.env["GC_JSONL_LOCAL_HISTORY_SEAL"] = tc.days, tc.seal
			f.env["GC_JSONL_ARCHIVE_REPO"], f.env["GC_PACK_STATE_DIR"] = "/nonexistent/retention-fixture", ""
			if tc.want == "" {
				f.plan(t, "disabled", "days-zero", tc.args...)
			} else {
				f.usageError(t, tc.want, tc.args...)
			}
			if len(f.calls(t)) != 0 {
				t.Error("validation precedence invoked Git before resolution was permitted")
			}
		})
	}
	for _, missing := range []string{"jq", "git"} {
		t.Run("dependency-before-days-"+missing, func(t *testing.T) {
			f := newDueRetainHistory(t)
			f.withoutDependency(t, missing)
			f.env["GC_JSONL_LOCAL_HISTORY_DAYS"] = "abc"
			retainOneDiagnostic(t, f.usageError(t, missing))
			f.env["GC_JSONL_LOCAL_HISTORY_DAYS"] = "0"
			retainOneDiagnostic(t, f.usageError(t, missing))
		})
	}
	for _, flag := range []string{"-h", "--help"} {
		t.Run("help-is-first-"+flag, func(t *testing.T) {
			f := newDueRetainHistory(t)
			f.withoutDependency(t, "jq")
			f.env["GC_JSONL_LOCAL_HISTORY_DAYS"] = "abc"
			r := f.invoke(t, flag, "--no-such-flag")
			if r.code != 0 || strings.TrimSpace(r.stdout) != "" || !strings.Contains(strings.ToLower(r.stderr), "usage") || len(r.calls) != 0 {
				t.Error("ordered -h must print usage and exit before dependencies or later flags")
			}
			f.usageError(t, "--no-such-flag", "--no-such-flag", flag)
		})
	}
	t.Run("state-after-valid-archive", func(t *testing.T) {
		f := newDueRetainHistory(t)
		f.env["GC_PACK_STATE_DIR"] = ""
		f.env["GC_JSONL_ARCHIVE_BRANCH"] = ""
		f.usageError(t, "state")
	})
}

func TestJsonlArchiveRetainPlanAnchorAtCutoffBoundary(t *testing.T) {
	// Keep the tip inside the window when the fake clock moves one second
	// earlier; that case must test the anchor, not future-tip eligibility.
	f := newRetainHistory(t, 15*retainDay, 10*retainDay, 7*retainDay, retainDay)
	for _, tc := range []struct{ shift, anchor int64 }{{0, 2}, {-1, 1}, {1, 2}} {
		t.Run(fmt.Sprint(tc.shift), func(t *testing.T) {
			f.env["RETAIN_NOW"] = fmt.Sprint(f.now + tc.shift)
			p := f.plan(t, "planned", "due")
			if p["anchor"] != f.ids[tc.anchor] {
				t.Errorf("boundary anchor=%v, want commit%d", p["anchor"], tc.anchor)
			}
			retainNumber(t, p, "anchor_committed_at", f.times[tc.anchor])
			retainNumber(t, p, "now_epoch", f.now+tc.shift)
			retainNumber(t, p, "cutoff_epoch", f.now+tc.shift-7*retainDay)
		})
	}
	t.Run("committer-time-not-author-time", func(t *testing.T) {
		f := newRetainHistory(t, 15*retainDay, 10*retainDay, 7*retainDay, retainDay)
		for _, index := range []int{2, 3} {
			f.rewriteCommit(t, index, func(body string) string {
				lines := strings.Split(body, "\n")
				for i, line := range lines {
					if strings.HasPrefix(line, "author ") {
						lines[i] = fmt.Sprintf("author Distinct clock <clock@example.invalid> %d +0000", f.now+retainDay)
					}
				}
				return strings.Join(lines, "\n")
			})
		}
		p := f.plan(t, "planned", "due")
		if p["anchor"] != f.ids[2] {
			t.Error("anchor selection must use committer time despite future author dates")
		}
		retainNumber(t, p, "anchor_committed_at", f.times[2])
	})
}

func TestJsonlArchiveRetainPlanAnchorIgnoresBackdatedCommitNearTip(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ages   []int64
		anchor int
	}{
		{"backdated-near-tip", []int64{15 * retainDay, 10 * retainDay, 7 * retainDay, 5 * retainDay, 0}, 2},
		{"future-mid-chain", []int64{15 * retainDay, 10 * retainDay, -retainDay, 7 * retainDay, 0}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRetainHistory(t, tc.ages...)
			if tc.name == "backdated-near-tip" {
				f.git(t, 0, "", "-C", f.repo, "reset", "--hard", f.ids[3])
				f.commit(t, 100, "backdated-1970")
				f.commit(t, f.now, "current-tip")
			}
			if p := f.plan(t, "planned", "due"); p["anchor"] != f.ids[tc.anchor] {
				t.Errorf("root-to-tip leading-run anchor=%v, want commit%d", p["anchor"], tc.anchor)
			}
		})
	}
}

func TestJsonlArchiveRetainPlanDueAndNotDue(t *testing.T) {
	t.Run("sixteen-daily-snapshots", func(t *testing.T) {
		var ages []int64
		for day := int64(15); day >= 0; day-- {
			ages = append(ages, day*retainDay)
		}
		f := newRetainHistory(t, ages...)
		p := f.plan(t, "planned", "due")
		for key, want := range map[string]int64{"days": 7, "now_epoch": f.now, "cutoff_epoch": f.now - 7*retainDay, "anchor_committed_at": f.times[8], "dropped_commits": 8, "retained_commits": 8} {
			retainNumber(t, p, key, want)
		}
		for key, want := range map[string]string{"mode": "local-only", "tip": f.ids[15], "root": f.ids[0], "anchor": f.ids[8], "seal": "none"} {
			if p[key] != want {
				t.Errorf("plan %s=%v, want%q", key, p[key], want)
			}
		}
		if pushed, ok := p["pushed_before"].(bool); !ok || pushed {
			t.Error("plan must report JSON boolean pushed_before=false")
		}
	})
	for _, tc := range []struct {
		name, status, reason string
		ages                 []int64
	}{
		{"empty-branch", "not-due", "history-inside-window", nil},
		{"inside", "not-due", "history-inside-window", []int64{3 * retainDay, 0}},
		{"one-commit", "not-due", "history-inside-window", []int64{0}},
		{"already-rooted", "not-due", "already-rooted", []int64{10 * retainDay, 0}},
		{"hysteresis-exact", "not-due", "hysteresis-not-reached", []int64{8 * retainDay, 7 * retainDay, 0}},
		{"hysteresis-one-second-older", "planned", "due", []int64{8*retainDay + 1, 7 * retainDay, 0}},
		{"quiet", "skipped", "tip-outside-window", []int64{15 * retainDay, 10 * retainDay}},
	} {
		t.Run(tc.name, func(t *testing.T) { newRetainHistory(t, tc.ages...).plan(t, tc.status, tc.reason) })
	}
	t.Run("sparse", func(t *testing.T) {
		var ages []int64
		for day := int64(0); day <= 10; day++ {
			ages = append(ages, (20-day)*retainDay)
		}
		ages = append(ages, 0)
		f := newRetainHistory(t, ages...)
		p := f.plan(t, "planned", "due")
		if p["anchor"] != f.ids[10] {
			t.Error("sparse history must retain the day10 anchor and day20 tip")
		}
		retainNumber(t, p, "retained_commits", 2)
	})
}

func TestJsonlArchiveRetainPlanSkipsEveryIneligibleShape(t *testing.T) {
	cases := []struct {
		name, reason string
		prepare      func(*testing.T, *retainHistoryFixture)
	}{
		{"remote", "remote-configured", func(t *testing.T, f *retainHistoryFixture) {
			f.git(t, 0, "", "-C", f.repo, "remote", "add", "origin", filepath.Join(t.TempDir(), "never-contacted"))
		}},
		{"detached", "detached-head", func(t *testing.T, f *retainHistoryFixture) {
			f.git(t, 0, "", "-C", f.repo, "checkout", "--detach", "-q")
		}},
		{"branch", "branch-mismatch", func(_ *testing.T, f *retainHistoryFixture) { f.env["GC_JSONL_ARCHIVE_BRANCH"] = "different" }},
		{"keep-pack", "keep-pack", func(t *testing.T, f *retainHistoryFixture) {
			retainWrite(t, filepath.Join(f.repo, ".git", "objects", "pack", "fixture.keep"), "preserve\n")
		}},
		{"alternates", "alternates", func(t *testing.T, f *retainHistoryFixture) {
			retainWrite(t, filepath.Join(f.repo, ".git", "objects", "info", "alternates"), "")
		}},
		{"linked-worktree", "linked-worktree", func(t *testing.T, f *retainHistoryFixture) {
			other := filepath.Join(t.TempDir(), "linked")
			f.git(t, 0, "", "-C", f.repo, "worktree", "add", "--detach", "-q", other)
			f.extraRoots = append(f.extraRoots, other)
		}},
		{"linked-worktree-gitfile", "linked-worktree", func(t *testing.T, f *retainHistoryFixture) {
			other := filepath.Join(t.TempDir(), "linked")
			f.git(t, 0, "", "-C", f.repo, "worktree", "add", "--force", "-q", other, "main")
			f.extraRoots = append(f.extraRoots, f.repo)
			f.repo, f.env["GC_JSONL_ARCHIVE_REPO"] = other, other
		}},
		{"spike-object", "spike-alert-pending", func(t *testing.T, f *retainHistoryFixture) {
			f.writeState(t, "", `{"pending_spike_alerts":{"beads":{"pending":true}}}`)
		}},
		{"spike-legacy", "spike-alert-pending", func(t *testing.T, f *retainHistoryFixture) {
			f.writeState(t, "", `{"pending_spike_alert":{"database":"beads"}}`)
		}},
		{"future-tip", "clock-behind-tip", func(t *testing.T, f *retainHistoryFixture) { f.commit(t, f.now+1, "future-tip") }},
		{"old-tip", "tip-outside-window", func(_ *testing.T, f *retainHistoryFixture) { f.env["RETAIN_NOW"] = fmt.Sprint(f.now + 7*retainDay) }},
		{"bad-state", "unreadable", func(t *testing.T, f *retainHistoryFixture) { f.writeState(t, "", "{"); f.writeState(t, ".bak", "[]") }},
		{"merge", "merge-in-history", func(t *testing.T, f *retainHistoryFixture) {
			tree := f.git(t, 0, "", "-C", f.repo, "rev-parse", "HEAD^{tree}")
			merge := f.git(t, f.now, "merge fixture\n", "-C", f.repo, "commit-tree", tree, "-p", f.ids[3], "-p", f.ids[1])
			f.git(t, 0, "", "-C", f.repo, "update-ref", "refs/heads/main", merge)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { f := newDueRetainHistory(t); tc.prepare(t, f); f.plan(t, "skipped", tc.reason) })
	}
	for _, ref := range []string{"refs/tags/v1", "refs/heads/other", "refs/remotes/fixture/main", "refs/stash", "refs/notes/fixture"} {
		t.Run(ref, func(t *testing.T) {
			f := newDueRetainHistory(t)
			f.git(t, 0, "", "-C", f.repo, "update-ref", ref, f.ids[3])
			f.plan(t, "skipped", "extra-ref")
		})
	}
	t.Run("every-used-probe-fails-closed", func(t *testing.T) {
		control := newDueRetainHistory(t)
		control.plan(t, "planned", "due")
		seen := map[string]bool{}
		for _, call := range control.calls(t) {
			probe := retainProbeVerb(call.Args)
			if probe == "" || seen[probe] {
				continue
			}
			seen[probe] = true
			t.Run(probe, func(t *testing.T) {
				f := newDueRetainHistory(t)
				f.env["RETAIN_GIT_FAIL"] = probe
				f.plan(t, "skipped", "unreadable")
			})
		}
		if len(seen) == 0 {
			t.Error("planned control did not exercise real Git probes")
		}
	})
	for _, header := range []string{"encoding ISO-8859-1", "gpgsig fixture\n continuation", "mergetag fixture\n continuation", "unknown-header fixture\n continuation"} {
		for _, index := range []int{2, 3} {
			t.Run(fmt.Sprintf("%s-at-%d", strings.Fields(header)[0], index), func(t *testing.T) {
				f := newDueRetainHistory(t)
				f.extraHeader(t, index, header)
				f.plan(t, "skipped", "unreplayable-commit")
			})
		}
	}
	t.Run("dropped-header-is-irrelevant", func(t *testing.T) {
		f := newDueRetainHistory(t)
		f.extraHeader(t, 0, "unknown-header fixture")
		f.plan(t, "planned", "due")
	})
	t.Run("headers-only-checked-when-due", func(t *testing.T) {
		f := newRetainHistory(t, 10*retainDay, 0)
		f.extraHeader(t, 1, "unknown-header fixture")
		f.plan(t, "not-due", "already-rooted")
	})
	t.Run("earliest-reason", func(t *testing.T) {
		f := newDueRetainHistory(t)
		f.git(t, 0, "", "-C", f.repo, "remote", "add", "origin", filepath.Join(t.TempDir(), "never-contacted"))
		f.git(t, 0, "", "-C", f.repo, "checkout", "--detach", "-q")
		f.plan(t, "skipped", "remote-configured")
		f.env["RETAIN_GIT_FAIL"] = "all"
		f.plan(t, "skipped", "unreadable")
	})
}

func retainWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestJsonlArchiveRetainPlanLiveCityShapeStaysEligible(t *testing.T) {
	f := newDueRetainHistory(t)
	f.writeState(t, "", `{"pending_archive_push":true,"last_logged_mode":"local-only","pending_spike_alerts":{}}`)
	f.git(t, 0, "", "-C", f.repo, "update-ref", "refs/jsonl-archive-retain/fixture", f.ids[3])
	f.plan(t, "planned", "due")
}

func TestJsonlArchiveRetainPlanStateProbePrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, primary, backup, status, reason string
	}{
		{"primary-wins", `{}`, `{"pending_spike_alerts":{"db":{}}}`, "planned", "due"},
		{"backup-fallback", `{`, `{}`, "planned", "due"},
		{"both-invalid", `{`, `[]`, "skipped", "unreadable"},
		{"neither-exists", "", "", "planned", "due"},
		{"backup-spike", `{`, `{"pending_spike_alert":{"database":"beads"}}`, "skipped", "spike-alert-pending"},
		{"primary-nonobject", `[]`, `{}`, "planned", "due"},
		{"primary-only-invalid", `{`, "", "skipped", "unreadable"},
		{"backup-only-invalid", "", `{`, "skipped", "unreadable"},
		{"backup-only-spike", "", `{"pending_spike_alerts":{"db":{}}}`, "skipped", "spike-alert-pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDueRetainHistory(t)
			if tc.primary != "" {
				f.writeState(t, "", tc.primary)
			}
			if tc.backup != "" {
				f.writeState(t, ".bak", tc.backup)
			}
			f.plan(t, tc.status, tc.reason)
		})
	}
}

func TestJsonlArchiveRetainPlanReportsPushedBefore(t *testing.T) {
	for _, value := range []string{"", "2026-01-01T00:00:00Z"} {
		t.Run("last-push-"+value, func(t *testing.T) {
			f := newDueRetainHistory(t)
			f.writeState(t, "", fmt.Sprintf(`{"last_push_at":%q}`, value))
			p := f.plan(t, "planned", "due")
			if got, ok := p["pushed_before"].(bool); !ok || got != (value != "") {
				t.Error("pushed_before must be an informational JSON boolean")
			}
		})
	}
}

func TestJsonlArchiveRetainPlanDryRunMutatesNothing(t *testing.T) {
	for _, shape := range []string{"due", "skipped", "not-due"} {
		t.Run(shape, func(t *testing.T) {
			f := newDueRetainHistory(t)
			f.writeState(t, "", `{}`)
			f.writeState(t, ".bak", `{"pending_archive_push":true}`)
			f.extraRoots = append(f.extraRoots, t.TempDir())
			retainWrite(t, filepath.Join(f.extraRoots[0], "control"), "outside worktree control\n")
			before := f.snapshot(t)
			// Negative control: an otherwise harmless new lock/marker must
			// change the inventory, not just hashes of pre-existing files.
			marker := filepath.Join(f.repo, ".git", "mutation-control.lock")
			retainWrite(t, marker, "")
			if reflect.DeepEqual(before, f.snapshot(t)) {
				t.Fatal("snapshot inspector missed a new marker")
			}
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
			switch shape {
			case "skipped":
				f.writeState(t, "", `{"pending_spike_alerts":{"db":{}}}`)
				f.plan(t, "skipped", "spike-alert-pending")
			case "not-due":
				f.plan(t, "not-due", "history-inside-window", "--days", "20")
			default:
				f.plan(t, "planned", "due")
			}
		})
	}
}

func TestJsonlArchiveRetainPlanShallowArchiveStaysEligible(t *testing.T) {
	var ages []int64
	for day := int64(15); day >= 0; day-- {
		ages = append(ages, day*retainDay)
	}
	f := newRetainHistory(t, ages...)
	clone := filepath.Join(t.TempDir(), "shallow")
	f.git(t, 0, "", "clone", "--depth", "12", "-q", (&url.URL{Scheme: "file", Path: f.repo}).String(), clone)
	f.extraRoots = append(f.extraRoots, f.repo)
	f.repo = clone
	f.env["GC_JSONL_ARCHIVE_REPO"] = clone
	f.git(t, 0, "", "-C", clone, "remote", "remove", "origin")
	if f.git(t, 0, "", "-C", clone, "rev-parse", "--is-shallow-repository") != "true" {
		t.Fatal("fixture is not a real shallow clone")
	}
	p := f.plan(t, "planned", "due")
	if p["root"] != f.ids[4] {
		t.Error("shallow boundary must be the planner root")
	}
}

func TestJsonlArchiveRetainPlanIgnoresAmbientGitEnv(t *testing.T) {
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		t.Run(name, func(t *testing.T) {
			f, other := newDueRetainHistory(t), newDueRetainHistory(t)
			other.commit(t, other.now, "distinct-foreign-tip")
			f.extraRoots = append(f.extraRoots, other.repo)
			f.env[name] = filepath.Join(other.repo, ".git")
			if name == "GIT_WORK_TREE" {
				f.env[name] = other.repo
			}
			if name == "GIT_INDEX_FILE" {
				f.env[name] = filepath.Join(other.repo, ".git", "index")
			}
			if strings.Contains(name, "OBJECT") {
				f.env[name] = filepath.Join(other.repo, ".git", "objects")
			}
			if p := f.plan(t, "planned", "due"); p["tip"] != f.ids[3] {
				t.Error("ambient Git controls redirected the plan")
			}
		})
	}
}

func retainProbeVerb(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-C" || args[i] == "-c" || args[i] == "--git-dir" || args[i] == "--work-tree" {
			i++
			continue
		}
		if !strings.HasPrefix(args[i], "-") {
			return args[i]
		}
	}
	return ""
}

func TestJsonlArchiveRetainFixtureBoundaries(t *testing.T) {
	f := newDueRetainHistory(t)
	for i, id := range f.ids {
		if got := f.git(t, 0, "", "-C", f.repo, "show", "-s", "--format=%ct", id); got != fmt.Sprint(f.times[i]) {
			t.Error("dated-history fixture did not set real committer time")
		}
	}
	run := func(program string, args ...string) ([]byte, error) {
		cmd := scriptCmd("", filepath.Join(f.bin, program), f.env)
		cmd.Args = append(cmd.Args, args...)
		filtered := cmd.Env[:0]
		for _, entry := range cmd.Env {
			if !strings.HasPrefix(entry, "GIT_") {
				filtered = append(filtered, entry)
			}
		}
		cmd.Env = filtered
		return cmd.CombinedOutput()
	}
	before := f.snapshot(t)
	if out, err := run("git", "-C", f.repo, "rev-parse", "HEAD"); err != nil || strings.TrimSpace(string(out)) != f.ids[3] {
		t.Fatalf("pass-through spy did not read the real archive: %v\n%s", err, out)
	}
	if _, err := run("git", "-C", f.repo, "update-ref", "refs/heads/forbidden", f.ids[0]); err == nil {
		t.Error("spy did not refuse a mutating Git command")
	}
	// Even a broken spy must not contact a host: use a nonexistent local
	// file transport, and a fixture with no configured submodules.
	missingRemote := (&url.URL{Scheme: "file", Path: filepath.Join(t.TempDir(), "never-created")}).String()
	for _, args := range [][]string{
		{"ls-remote", missingRemote},
		{"pull", missingRemote},
		{"submodule", "update", "--init"},
		{"archive", "--remote=" + missingRemote, "HEAD"},
		{"log", "--output=" + filepath.Join(f.repo, "forbidden-output")},
		{"log", "--output", filepath.Join(f.repo, "forbidden-output")},
	} {
		if _, err := run("git", append([]string{"-C", f.repo}, args...)...); err == nil {
			t.Errorf("spy did not refuse unsafe Git command %s", args[0])
		}
	}
	calls := f.calls(t)
	if len(calls) != 8 || calls[0].Forbidden || len(calls[0].Env) != 0 {
		t.Error("spy failed to record read/write and ambient-control boundaries")
	}
	for _, call := range calls[1:] {
		if !call.Forbidden {
			t.Error("spy failed to mark a refused operation")
		}
	}
	f.env["RETAIN_GIT_FAIL"] = "symbolic-ref"
	_, probeErr := run("git", "-C", f.repo, "symbolic-ref", "-q", "--short", "HEAD")
	var exitErr *exec.ExitError
	if !errors.As(probeErr, &exitErr) || exitErr.ExitCode() != 128 {
		t.Error("unreadable probe injection must differ from ordinary detached-HEAD exit1")
	}
	f.env["RETAIN_GIT_FAIL"] = ""
	if !reflect.DeepEqual(before, f.snapshot(t)) {
		t.Error("spy control modified the fixture")
	}
	if out, err := run("date", "+%s"); err != nil || strings.TrimSpace(string(out)) != fmt.Sprint(f.now) {
		t.Error("clock fixture did not return the pinned epoch")
	}
}
