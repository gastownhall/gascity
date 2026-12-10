# Reconciler read boundaries

Reuse the current tick's session snapshot for observational consumers after
reconciliation folds its changes into it. Startup preserves its legacy
post-reconcile wait-nudge census read. Do not retain snapshots across ticks.
Delivery, claim, conditional-write and fresh-cycle guards must keep their
authoritative live reads. A missing or degraded census cannot prove absence.

The `gc trace` operation `bd_read_counts` measures bd runner read attempts in
the tick's store interval, grouped by directory, caller and operation. A tick
skipped by the filesystem-pressure gate records no phase summary. This
includes background reads of those stores, not just the tick goroutine; two
overlapping intervals may observe the same call. Cache/native reads and writes
are excluded. These are call counts, not subprocess leader counts.
