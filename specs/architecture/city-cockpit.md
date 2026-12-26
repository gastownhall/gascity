# City cockpit

The city Home page shows activity, usage, sessions, runs and system health.
The dashboard returned to the open-source build in
[#4261](https://github.com/gastownhall/gascity/pull/4261) on July 14, 2026.
This record covers the embedded dashboard and the public APIs from the
[original plan](../plans/archive/0002-city-cockpit-overview.md).

## Reads

The [dashboard client](../../internal/api/dashboardspa/web/frontend/src/supervisor/client.ts)
uses `cityUsage` and `runCensus`. On July 15, 2026,
[#4267](https://github.com/gastownhall/gascity/pull/4267) added the
counts-only read. The [client test](../../internal/api/dashboardspa/web/frontend/src/supervisor/client.test.ts)
checks that polling fetches totals without downloading individual session
usage or full run rows.

- `usage?aggregate_only=true` omits the per-session breakdown.
  [The usage handler](../../internal/api/handler_usage.go) reads a bounded
  tail of local estimates. It reports partial data, unpriced calls and
  recording state. A nonlocal sink makes this reading unavailable.
- `runs/census` returns counts for all eight run states, independent of
  pagination. [The runs handler](../../internal/api/huma_handlers_runs.go)
  and [projection tests](../../internal/runproj/canonical_status_test.go)
  cover the complete census. The pipeline displays the four nonterminal
  states. A warming projection cannot supply a reliable zero.

## Display and checks

[CockpitHome](../../internal/api/dashboardspa/web/frontend/src/routes/CockpitHome.tsx)
samples successive usage readings for the trace. Instruments stay visible
when a source goes stale or fails. The
[page tests](../../internal/api/dashboardspa/web/frontend/src/routes/CockpitHome.test.tsx)
cover those states and [instrument tests](../../internal/api/dashboardspa/web/frontend/src/components/cockpit/Instruments.test.tsx)
check accessible names, stage counts and health indicators.
[#4252](https://github.com/gastownhall/gascity/pull/4252) records the browser
and accessibility checks at desktop and mobile widths.

[TestHandleUsageAggregateOnlyOmitsSessionBreakdown](../../internal/api/handler_usage_test.go)
and [TestRunsCensusWireContainsOnlyCountsAndPartialProvenance](../../internal/api/huma_handlers_runs_test.go)
check the response boundaries.
