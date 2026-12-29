package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
)

// Kills: a store that keeps failing reported OK, or one below the threshold
// reported failing; a controller that does not answer, has not started its
// demand reads or runs legacy reported as a failure; an error where a
// warning is due; and a warning that names no store, count, duration,
// consequence or fix.
func TestV2DemandReadyDoctorCheck(t *testing.T) {
	run := func(store string, failures int, over time.Duration) demandReadyStoreStatus {
		return demandReadyStoreStatus{
			Store: store, Failures: failures, KeepsFailing: failures >= demandReadyWarnAfter,
			FailingForMS: over.Milliseconds(), LastFailureAgeMS: time.Minute.Milliseconds(), LastFailure: "the store spent its read budget",
		}
	}
	watched := func(stores ...demandReadyStoreStatus) demandReadyStatus {
		return demandReadyStatus{Started: true, Watched: true, WarnAfter: demandReadyWarnAfter, Stores: stores}
	}
	for _, tc := range []struct {
		name                               string
		st                                 demandReadyStatus
		err                                error
		wantStatus                         doctor.CheckStatus
		wantMessage, wantDetails, wantHint []string
	}{
		{
			name: "controller not answering", err: errors.New("connecting to controller: no such socket"),
			wantStatus:  doctor.StatusOK,
			wantMessage: []string{"v2 demand Ready reads: state unknown (controller not answering, or a gc that predates the demand-ready status)"},
			wantDetails: []string{"connecting to controller: no such socket"},
		},
		{
			name: "demand reads not started", st: demandReadyStatus{},
			wantStatus:  doctor.StatusOK,
			wantMessage: []string{"v2 demand Ready reads: state unknown (the controller has not started its demand reads)"},
		},
		{
			name: "legacy controller", st: demandReadyStatus{Started: true, WarnAfter: demandReadyWarnAfter},
			wantStatus:  doctor.StatusOK,
			wantMessage: []string{"v2 demand Ready reads: not watched (the controller runs the legacy reconciler)"},
		},
		{
			name: "healthy", st: watched(),
			wantStatus:  doctor.StatusOK,
			wantMessage: []string{"v2 demand Ready reads: none keeps failing"},
		},
		{
			name: "below the threshold", st: watched(run("store-a", 2, 5*time.Minute)),
			wantStatus:  doctor.StatusOK,
			wantMessage: []string{"v2 demand Ready reads: none keeps failing"},
			wantDetails: []string{"store store-a: 2 consecutive failure(s) over 5m0s, the last 1m0s ago (below the 3 that raise the warning): the store spent its read budget"},
		},
		{
			name: "one store keeps failing", st: watched(run("store-a", 10, 64*time.Minute), run("store-b", 1, time.Minute)),
			wantStatus: doctor.StatusWarning,
			wantMessage: []string{"the live Ready read keeps failing on store store-a (10 consecutive failures over 1h4m0s); while it keeps failing, " +
				"new pool sessions are not started for templates whose demand comes from that store, " +
				"and, across the city, work held by exited sessions is not released and demand repairs are skipped"},
			wantDetails: []string{
				"store store-a: 10 consecutive failure(s) over 1h4m0s, the last 1m0s ago (keeps failing): the store spent its read budget",
				"store store-b: 1 consecutive failure(s) over 1m0s, the last 1m0s ago (below the 3 that raise the warning)",
				"orphan release and stranded-claim detection are skipped and the work ladder holds its fresh restarts",
			},
			wantHint: []string{"run `gc doctor --check v2-demand-migrations --check-timeout 15m --fix` to apply the migration repairs meanwhile", "`gc doctor --check v2-demand-ready --verbose`"},
		},
		{
			name: "two stores keep failing", st: watched(run("store-a", 3, 11*time.Minute), run("store-b", 4, 20*time.Minute)),
			wantStatus: doctor.StatusWarning,
			wantMessage: []string{
				"keeps failing on store store-a (3 consecutive failures over 11m0s), store store-b (4 consecutive failures over 20m0s); while they keep failing,",
				"templates whose demand comes from those stores",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := newV2DemandReadyDoctorCheck(func(cityPath string) (demandReadyStatus, error) {
				if cityPath != "/city" {
					t.Errorf("asked the controller of %q, want /city", cityPath)
				}
				return tc.st, tc.err
			})
			r := check.Run(&doctor.CheckContext{CityPath: "/city"})
			if r.Name != "v2-demand-ready" || r.Status != tc.wantStatus {
				t.Fatalf("%s: %s, want status %d", r.Name, formatCheckResult(r), tc.wantStatus)
			}
			for _, want := range tc.wantMessage {
				if !strings.Contains(r.Message, want) {
					t.Errorf("message %q lacks %q", r.Message, want)
				}
			}
			details := strings.Join(r.Details, "\n")
			for _, want := range tc.wantDetails {
				if !strings.Contains(details, want) {
					t.Errorf("details\n%s\nlack %q", details, want)
				}
			}
			for _, want := range tc.wantHint {
				if !strings.Contains(r.FixHint, want) {
					t.Errorf("hint %q lacks %q", r.FixHint, want)
				}
			}
			if tc.wantStatus == doctor.StatusOK && r.FixHint != "" {
				t.Errorf("an OK result carries the hint %q", r.FixHint)
			}
		})
	}
}

// formatCheckResult renders a result for a failure message.
func formatCheckResult(r *doctor.CheckResult) string {
	return "status " + map[doctor.CheckStatus]string{doctor.StatusOK: "ok", doctor.StatusWarning: "warning", doctor.StatusError: "error"}[r.Status] + ": " + r.Message
}

// Kills: a stopped city reported as failing. The check's own query, against
// a city whose controller socket does not exist, leaves the state unknown;
// nothing is listening, and no store is opened.
func TestV2DemandReadyDoctorCheckOnAStoppedCity(t *testing.T) {
	r := newV2DemandReadyDoctorCheck(queryDemandReadyStatus).Run(&doctor.CheckContext{CityPath: t.TempDir()})
	if r.Status != doctor.StatusOK || !strings.Contains(r.Message, "state unknown (controller not answering") {
		t.Fatalf("%s, want OK with the state unknown", formatCheckResult(r))
	}
	if len(r.Details) != 1 || !strings.Contains(r.Details[0], "connecting to controller") {
		t.Fatalf("details = %q, want the failed connection", r.Details)
	}
}

// Kills: a check that asks a controller with no city to ask about, or
// panics without a context.
func TestV2DemandReadyDoctorCheckWithoutACity(t *testing.T) {
	check := newV2DemandReadyDoctorCheck(func(string) (demandReadyStatus, error) {
		t.Fatal("asked a controller with no city")
		return demandReadyStatus{}, nil
	})
	for _, ctx := range []*doctor.CheckContext{nil, {}} {
		if r := check.Run(ctx); r.Status != doctor.StatusOK || !strings.Contains(r.Message, "state unknown") {
			t.Fatalf("%s, want OK with the state unknown", formatCheckResult(r))
		}
	}
}
