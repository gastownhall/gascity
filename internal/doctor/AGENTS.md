# Doctor checks

Read the root AGENTS.md and TESTING.md before changing checks.

order-outcome-healthy remains advisory and monitors the same enabled,
unsuspended cron/cooldown orders as order-firing-current.

Outcome history is a bounded newest-first read, including in-flight rotation
segments. A success ends a streak, but reading continues far enough to find
controller starts that can excuse trailing failures. A threshold warning
requires failures with fully inspected grace windows; persistently failing
orders must not require reading every archive.

An undecided order uses (threshold + 1) expected cadences, including the
dispatch floor, with a 24h minimum. Invalid schedules use that minimum; cadence
validation belongs to the firing check. Weekly/monthly orders can require many
archives. Anchor at the newest observed outcome of any order. Before finding
one, use retained event time with one long stop gap excluded; this fallback is
bounded and does not prove the whole history contains no outcome.

Incomplete streaks say "at least"; horizon-limited absence and below-threshold
counts name the time inspected. Keep existing full-read event APIs unchanged
and add no on-disk summary or state.

Verify with bazel test //internal/doctor:doctor_test //internal/events:events_test.
Regression fixtures must prove early stopping with an unreadable older archive,
not only assert a fast runtime.
