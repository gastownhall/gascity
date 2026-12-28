//go:build acceptance_a

package acceptance_test

import (
	"slices"
	"testing"
)

func TestOrderRunsInFlightAt(t *testing.T) {
	event := func(seq uint64, typ, subject string) orderLifecycleEvent {
		return orderLifecycleEvent{Seq: seq, Type: typ, Subject: subject}
	}
	const head = 10
	for _, tc := range []struct {
		name   string
		events []orderLifecycleEvent
		want   []string
	}{
		{"no events", nil, nil},
		{"fired only", []orderLifecycleEvent{event(1, "order.fired", "a")}, []string{"a"}},
		{"fired then completed", []orderLifecycleEvent{event(1, "order.fired", "a"), event(2, "order.completed", "a")}, nil},
		{"fired then failed", []orderLifecycleEvent{event(1, "order.fired", "a"), event(2, "order.failed", "a")}, nil},
		{"failed with no fired", []orderLifecycleEvent{event(1, "order.failed", "a")}, nil},
		{"fired again after completing", []orderLifecycleEvent{event(1, "order.fired", "a"), event(2, "order.completed", "a"), event(3, "order.fired", "a")}, []string{"a"}},
		{"completed after head", []orderLifecycleEvent{event(9, "order.fired", "a"), event(11, "order.completed", "a")}, []string{"a"}},
		{"fired at head", []orderLifecycleEvent{event(head, "order.fired", "a")}, []string{"a"}},
		{"fired after head", []orderLifecycleEvent{event(11, "order.fired", "a")}, nil},
		{"two subjects", []orderLifecycleEvent{event(1, "order.fired", "b"), event(2, "order.fired", "a"), event(3, "order.completed", "b")}, []string{"a"}},
		{"unordered input", []orderLifecycleEvent{event(2, "order.completed", "a"), event(4, "order.fired", "b"), event(1, "order.fired", "a"), event(3, "order.completed", "b")}, []string{"b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := orderRunsInFlightAt(tc.events, head); !slices.Equal(got, tc.want) {
				t.Errorf("orderRunsInFlightAt() = %q, want %q", got, tc.want)
			}
		})
	}
}
