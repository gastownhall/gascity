# Preserve supported open-option selections

Supported model spellings can leave both an author's selection and gc's
default on a launch command. The architect's isolated probes report that
codex 0.169.0 refuses the duplicate selection, while Claude 2.1.357 silently
uses the later long-form model. This older gap remains after the reviewed
two-token long-form normalization fix. Priority stays P3.

This plan implements the ruling on `ga-0y1enop0`, returned in
`gcg-40791041`. The public spelling report is [#10206](https://github.com/gastownhall/gascity/issues/10206),
related to the earlier [#10191](https://github.com/gastownhall/gascity/issues/10191)
and pi preservation [#10204](https://github.com/gastownhall/gascity/issues/10204).
PM did not rerun the architect's offline CLI probes.

## Packages and dependencies

| Record | Purpose | Route or exit |
| --- | --- | --- |
| `ga-4kf4kr1a` | One complete test-first spelling scope, including implementation | `needs-tests` to validator, then the same bead to builder |
| `ga-1k5025x3` | Long-form normalization landing prerequisite | Unassigned, unrouted standing record; close only on actual-main proof |
| `ga-cpxavh4u` | Pi provider-group preservation landing prerequisite | Unassigned, unrouted standing record; close only on actual-main proof |
| `ga-28mgr626` | Separate `by_key` template inheritance contract | `needs-architecture` to architect |

The spelling bead has same-store **blocks** edges to both landing records.
They reference existing work `ga-5in1bby9` and `ga-1v259i5v` through
nonblocking related edges. Each package traces back to this goal with
`discovered-from`. The standing records carry `parent-record`, no intake
label and no route; they are not additional implementation work.

The long-form prerequisite is reviewed source
`5a2128a4255e071851ab2175f6036e41b0843e6c`, build `ga-b26z3dxp`, review
`ga-d3sdk5mr`, deploy `ga-5in1bby9`. The pi prerequisite is the existing
single scope `ga-1v259i5v`; its eventual implementation commit is not yet
recorded. Closing a build, test, review or deploy record does not prove
either content landed. Record real merged PR/main SHAs and content evidence,
including verified squash-merge evidence where appropriate, before closing
the corresponding landing record. Unknown reads keep it open.

Start tests and implementation only after **both** contents are on actual
`origin/main`, then branch from that main. Do not stack on a source branch
or plan PR #10192. Notify PM and mayor with `--notify` when actual landing
evidence is available. There is no second ready-to-build bead for this scope.

## Settled behavior

The architect selected existing schema data and one shared recognizer for
inference and stripping. Alias ownership stays in `options_schema`, with no
provider-name hardcoding and no new config field or API/OpenAPI surface.
Source names in the ruling refer to the reviewed long-form head; locate
their current equivalents after the prerequisites land.

For every open option, recognize a long `--flag=value` spelling wherever the
corresponding declared two-token spelling is owned, including curated
groups. Apply the same empty, dash-prefixed, templated-value and platform
refusals. Split a token only when consuming it; otherwise preserve its bytes.
Closed options retain their current behavior. Open effort options use the
same recognition rule; duplicate native effort behavior was not probed.

For a template `[F, "{value}"]`, derive alias `a` only from the **same
option's** choice with `flag_args = [F, x]` and `flag_aliases = [a, x]`.
The alias and canonical values must match. Read newly derived aliases only
from each layer's `args_append` before folding, and from agent args.
Do not read them from provider args, `Command` or composed command strings:
`python3 -m module` must retain its module. Listed choices continue working
in their existing contexts. A provider declaring no short alias gains none.

Precedence, highest first, is session override, agent args, agent option
defaults, then provider layers from child to parent. Within a provider layer,
`args_append` beats args, which beat option defaults. Within one list, the
last supported spelling wins. A curated choice name expands to its declared
flags; the winner appears once in the existing option-emission location.
Other arguments retain their order and bytes.

Command-level replacement strips a newly recognized equals spelling only
when re-emitting that option. Resume completion must recognize both the
template and equals forms, including options with no choices. Preserve the
existing effective-value behavior under explicit session overrides. ACPArgs
and `resume_command` are not layer-normalized, so stripping without
replacement would lose literal values. ACPArgs layer normalization remains
outside this scope.

Keep the pi contract: a group that was not inferred stays literal. In
particular, consuming `--model=m` must not discard `--provider=other`.
Preserve the existing declared-group gate on agent args.

Unsupported forms stay literal while gc emits its effective selection:
`-mX`, `-m=X`, `-c model=...`, empty/templated values, and an unlisted short
alias in provider args, `Command` or `resume_command`. The resulting native
error or precedence behavior remains a documented limit. A wrapper placing
`-m module` in `args_append` or agent args is still interpreted as a model.
Claude's declared short aliases normalize to its working long form even
though its CLI rejects a literal `-m`. Other CLIs were not probed.

## Required regression matrix

Assert on resolved launch and resume commands. “Once” means exactly one model
flag, not merely presence of the expected value.

| Row | Input or control | Required result |
| --- | --- | --- |
| 1 | Codex child `args_append = -m gpt-6.1-sol`, same default | One model, no literal `-m` |
| 2 | Listed/unlisted `--model=value`, different default | Author's value once |
| 3 | `--model a -m b` and `-m a --model=b` | `b` once |
| 4 | Agent short/equals `gpt-6.2`, provider append differs | `gpt-6.2` once |
| 5 | Parent short append with child default; parent default with child short append | Child value wins in both cases |
| 6 | Session override over every supported spelling | Override once on launch and resume |
| 7 | Claude `-m sonnet` | `--model claude-sonnet-5` once |
| 8 | Cursor/no-alias provider | Literal `-m x` retained; long equals form recognized |
| 9 | Python wrapper with provider args `-m wrapper_mod` | Wrapper bytes retained |
| 10 | Custom choice alias value differs from canonical flag value | No alias derived |
| 11 | `-mX`, `-m=X`, `--model=`, `--model={{x}}` | Tokens remain literal |
| 12 | Resume command with `--model=x` and model default, then session override | No duplicate at resolve; override replaces once |
| 13 | ACPArgs `--model=x`, no model default | Literal survives |
| 14 | Pi equals-form curated provider/model; unmatched provider/model | Curated group once; unmatched provider retained with model selected once |
| 15 | Existing spellings, closed/permission options and platform guards | Existing lines unchanged |

Rows 9, 10, 11, 13 and 15 are guards. The architect expects rows 1, 2, 4, 7
and 12 to fail on the allowed baseline from code inspection; these are **not
observed RED results**. Validator must author and observe genuine RED tests
after the landing gates, recording the pinned baseline and named failures.

## Documentation and verification

Update the `flag_template` recipe in `docs/guides/harness-recipes.md` and
comments on `ProviderOption.FlagTemplate` and `OptionChoice.FlagAliases`.
Regenerate the configuration reference and schema from their sources.
Describe the supported contexts and residuals honestly. Only configurations
using newly recognized spellings should see a drift restart; every other
launch line must remain byte-identical.

Use authoritative Bazel targets, named PASS evidence for filtered runs,
required repository checks/hooks and matching changed acceptance/integration
tiers. Keep generated and BUILD artifacts in sync, and update an owning
`AGENTS.md` if an invariant/boundary changes. A skip, platform absence or
unlisted test file is not a PASS.

Complexity has **zero growth against the pinned target/gate base** under
`complexity-zero-growth.md.tmpl`. A green base requires a green canonical
merge; a red base requires base/merge row comparison and a measured
`complexity-diff` with no new/regressed row or deleted function that still
lives. Do not edit `engdocs/complexity-baseline.json`.

## Separate inheritance finding

`ga-28mgr626` and [#10207](https://github.com/gastownhall/gascity/issues/10207)
track the source-inspected `by_key` loss of an omitted `FlagTemplate`.
`mergeProviderOptionByKey` backfills other fields but not that template.
No runtime reproduction is claimed. Architect must settle omitted, empty and
replacement templates, intentional closure and inheritance/removal behavior
before a separate implementation is commissioned. This contract question
does not widen or block the spelling scope.

PM planning closes only after this plan is committed, scoped-clean and
published with verified head/base. Downstream admission, route and target
claimability are recorded separately. The two landing records stay open
until their real landing exits; completing this plan proves no runtime fix
or main-branch landing.
