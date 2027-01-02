package main

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

func TestDemandClaimDivergenceClassifiesRouteStampedDuringQueryAsBenign(t *testing.T) {
	queryStartedAt := time.Date(2027, time.January, 1, 12, 0, 0, 500_000_000, time.UTC)
	for _, tt := range []struct {
		name       string
		routedAt   string
		readErr    error
		wantClass  string
		wantStderr bool
	}{
		{
			name:      "routed after query start",
			routedAt:  beadmeta.FormatRoutedAt(queryStartedAt.Add(time.Second)),
			wantClass: events.DemandClaimBenign,
		},
		{
			name:       "routed before query start",
			routedAt:   beadmeta.FormatRoutedAt(queryStartedAt.Add(-time.Second)),
			wantClass:  events.DemandClaimDivergence,
			wantStderr: true,
		},
		{
			// gc.routed_at is stored to whole seconds. Treat the query's second as
			// concurrent with the query and therefore possibly routed afterward.
			name:      "routed in query start second",
			routedAt:  beadmeta.FormatRoutedAt(queryStartedAt),
			wantClass: events.DemandClaimBenign,
		},
		{
			name:       "missing route timestamp",
			wantClass:  events.DemandClaimDivergence,
			wantStderr: true,
		},
		{
			name:       "unparseable route timestamp",
			routedAt:   "unreadable",
			wantClass:  events.DemandClaimDivergence,
			wantStderr: true,
		},
		{
			name:      "work row unreadable",
			routedAt:  beadmeta.FormatRoutedAt(queryStartedAt.Add(time.Second)),
			readErr:   errors.New("work row read failed"),
			wantClass: events.DemandClaimUnknown,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := events.NewFake()
			prev := demandDivergenceRecorder
			demandDivergenceRecorder = func(io.Writer) events.Recorder { return rec }
			t.Cleanup(func() { demandDivergenceRecorder = prev })

			metadata := map[string]string{beadmeta.RoutedToMetadataKey: "rig/worker"}
			if tt.routedAt != "" {
				metadata[beadmeta.RoutedAtMetadataKey] = tt.routedAt
			}
			bead := beads.Bead{ID: "wb-1", Status: "open", Type: "task", Metadata: metadata}
			ops := demandDivergenceOpsForBead(bead, tt.readErr)
			ops.Now = func() time.Time { return queryStartedAt }

			store := hookStore{dir: "/rig"}
			_, selected, err := selectStoreWithWorkRetrying("query", []hookStore{store}, store,
				func(string, string, []string) (string, error) { return "[]", nil }, &ops)
			if err != nil {
				t.Fatalf("selectStoreWithWorkRetrying: %v", err)
			}
			if !isZeroHookStore(selected) {
				t.Fatalf("selected store = %+v, want no work before diagnostic read", selected)
			}

			var stderr bytes.Buffer
			recordDemandClaimDivergence(hookClaimReasonNoWork, "/rig", divergenceOptions(demandSpawnEnv()...), ops, &stderr)

			if len(rec.Events) != 1 || rec.Events[0].Message != tt.wantClass {
				t.Fatalf("events = %+v, want one %q classification", rec.Events, tt.wantClass)
			}
			if gotStderr := stderr.Len() != 0; gotStderr != tt.wantStderr {
				t.Fatalf("stderr = %q, want diagnostic line present = %t", stderr.String(), tt.wantStderr)
			}
		})
	}
}
