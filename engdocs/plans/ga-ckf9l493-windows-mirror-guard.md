# Guard the Windows provider against script drift

Work scope: `ga-ckf9l493`, from architect ruling `ga-3sj6rd1a`.
Planning base: `7f092064ee5a38196556aaa925948c84d3f46067`.

The Windows provider implements the provider-owned arm of the bundled
`gc-beads-bd.sh`. Changes to that script currently have no Linux-enforced
reminder to update the Windows implementation. Add a platform-neutral text
guard tied to explicit markers in the native source. This scope changes
tests and comments; the three existing reconciliation scopes own behavior.

## Admission and evidence

PM fetched `origin/main` on 2026-11-30. The contract's exact witness,
`func runNativeBdProviderOwnedOp`, is present in
`cmd/gc/provider_owned_native_windows.go` at line 55 of the planning base.
The previous wait for PR #9592's code landing is satisfied. Observation
`ga-b75nhtmu` remains outside this start gate.

Using the contributor's extraction rule against the fetched script, PM
recomputed all 11 required hashes below. Each equals the contributor's
read-only evidence table at city artifact
`.gc/artifacts/gascity/ga-9eyr54za/evidence/mirror/mirror_test.go.txt`.
The other six parts remain pending. This is source evidence, with no new
runtime or Windows behavior claim.

The evidence kit's `check.py` reports 11 `same` and six `CHANGED` parts
against this checkout, whose HEAD equals the fetched planning base. A
separate comparison of the plan table, contributor table and extracted
source confirms all 11 hashes agree. Both native files are covered by
`gc_test`'s `*.go` data glob and by `//:repo_go_srcs` through
`//cmd/gc:bazel_go_srcs`; no data change is needed for the current files.

| Pinned script function | SHA-256 |
| --- | --- |
| `die` | `7547203de779181a99bf7db4ba832e39a511a5e64ec0a2440a9299c9eda011d1` |
| `trim_space` | `8f009f68472b45dff4fdf17507bc6930f0ec76f809c10d5a1291f3f285f18682` |
| `normalize_dolt_mode` | `171204388c24f28a13b016093170217ec4cd23a688770ed5bb995a00a8a74a0b` |
| `trace_bd_argv` | `b02209acba940544959a308f0d7077cb91f0f9e822c6e6a5a7d7712313a498bd` |
| `read_metadata_string_field` | `fe90149fc0e7aea108eb5b4f5114feaaaa749948d92f181504fe8d3354b291fd` |
| `scope_backend_is_dolt` | `ab31b3715e0baf781752af679dd98df2074def93a0b16366bfc46e51bea46455` |
| `provider_owned_scope_dir` | `76284fc9e333827889572032c34bfb72e9793378d326860876c9f0ccbf2edc9b` |
| `provider_owned_transport` | `81d251419656fe3b265ceca4043c4fd4d5b7d170494af90bd5ec2e9584412feb` |
| `provider_owned_retire_local_dolt` | `00d6a8c69208ebb278f13c6cb01361e43d12132c57de22248be2b9b082c0b9a8` |
| `provider_owned_proxy_root` | `d30891f44dbdeb42885adb4b672137c26b9fd7d8b05e0099331290e7b07d6f94` |
| `provider_owned_scope_shares_city_proxy_root` | `56592e07ee0200bead1ea8137aba5157f1d11e09529ab937ef18212522a6ae8b` |

## Work package and ordering

Keep `ga-ckf9l493` as the single test-first work bead. Validator authors
the tests and records RED; builder completes the checker and comment-only
native edits on that same bead. No second implementation bead is needed.
The architect already separated the three behavior scopes:

| Scope | Existing bead | Required guard landing |
| --- | --- | --- |
| R1 init and dispatch | `ga-bu9gyjjq` | Native function and exact guard test on current main |
| R2 config reads and run-bd | `ga-dio5jg1p` | Native function and exact guard test on current main |
| R3 recover | `ga-979ytp0s` | Native function and exact guard test on current main |

Preserve all existing dependencies, including the direct Windows release
blocker `ga-7y1y2b5t`. PM does not close this work bead to complete planning:
it moves to `needs-tests` and validator, then the same bead moves to builder.
Its implementation and deploy owners supply completion evidence. A bead
close alone never satisfies any sibling's source gate.

Windows-first priority and operator provenance remain those already recorded
on this bead through `ga-6mn5ae52`. Do not duplicate these four scopes or
rewrite prerequisite outcomes, admission limits or release criteria.

## Acceptance contract

The bead's complete architect contract remains authoritative. Preserve these
requirements through the validator-to-builder handoff:

1. Add `TestNativeBdProviderMirrorsTheScript` in `cmd/gc` without a build
   constraint. Read both embedded scripts through `bdpack.PackFS`; read all
   non-test `cmd/gc/provider_owned_native_*.go` files through
   `repoRootForLint(t)`, `os.ReadDir` and `os.ReadFile`, in name order. Missing
   inputs and zero matching native files fail. The test invokes no shell,
   jq or environment-dependent operation.
2. Put exactly one strict `// mirrors: <script file> <part>` marker where
   each of the 17 mirrored parts does its work. Allowed script files are
   `gc-beads-bd.sh` and `dolt-fsync-stall.sh`. Preserve the existing prose
   comments. Mark the currently unnamed main dispatch, `trim_space` at
   `trimPOSIXSpace`, and `provider_owned_scope_dir` at lifecycle's BEADS_DIR
   check and dirname operation. Beyond the header, native edits are comments.
3. Use one pure checker over script strings, native source, pinned and
   pending tables. Report each violation: unknown marker; table row with
   zero or multiple markers; overlap between tables; missing script part;
   changed pinned hash with part, expected and actual hash. Pending rows
   must still exist and have a marker; their text is not pinned.
4. Match the contributor's exact extraction: find `\n<name>() {\n`, omit
   its leading newline, and retain text through the first following
   `\n}\n` including the closing brace, excluding its trailing newline.
   Main dispatch starts at `# --- Main ---\n` and ends immediately before
   `# Set derived paths.\n`. Verify the 11 hashes against the table above.
5. Lay tables out one row per line with blank lines between scope blocks.
   Pinned has the 11 matching rows, then empty R1 init and dispatch,
   R2 config reads and run-bd, and R3 recover blocks. Pending has R1
   `main dispatch` and `op_provider_owned_init`; R2
   `provider_owned_scope_is_local`, `run_provider_owned_bd`,
   `scope_is_proxied`; R3 `op_provider_owned_lifecycle`. Pending reasons
   and scope comments contain no bead IDs.
6. Replace the native header's incomplete-parity/bead reference with the
   precise contract: the named test detects pinned script changes; follow
   the script, or explain the Windows exemption in one comment line
   beginning `Exempt on Windows:` directly below that part's marker,
   before refreshing its pin. Pending parts remain unreconciled.

## Test-first evidence and gates

Validator starts with in-memory mutations and compile-only checker scaffolding
if needed. Record actual RED for each of six subtests: flip a pinned byte;
delete a marker; duplicate a marker; introduce an unknown marker; put a part
in both tables; remove a pinned function. Assertions identify the affected
part. Never mutate repository scripts to manufacture failure. Builder then
records GREEN for those same tests and the real 11-pinned/6-pending source
case. Scaffold failure is test evidence, not a production failure claim.

The native files are present in the planning base's BUILD source inventory;
`//cmd/gc:gc_test` declares `//:repo_go_srcs` data. Verify actual runfiles
coverage when adding the test. Run `make bazel-sync` for the new file and
check that its BUILD entry is present. A Windows-only test in this package
cannot satisfy this scope.

Required implementation evidence:

```bash
bazel test //cmd/gc:gc_test \
  --test_filter=TestNativeBdProviderMirrorsTheScript \
  --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all
bazel test //cmd/gc:gc_test
make check
make check-hooks
```

Read test logs with unanchored `grep -a` and confirm actual `--- PASS:` lines
for the named test and all six mutations; the wrapper prefixes them with
byte 0x16. Unmatched filters, skips or omitted test files do not count.
The default package run must include nogo. Run active pre-commit hooks and
normal publication checks. This guard supplies Linux text-contract evidence;
it supplies no native Windows runtime proof or behavior reconciliation.

## Return conditions and publication

Return this same scope to architect with evidence if a part cannot be marked
once on current main, contributor extraction cannot find it, any of the 11
pins differs from the evidence table, or runfiles coverage needs a repo-wide
change. Leave PR #8559 and the read-only evidence kit untouched.

PM commits this plan on its own `docs/ga-ckf9l493-windows-mirror-guard`
branch, runs required checks, pushes normally and verifies the exact remote
SHA and clean tracked artifact. Only then relabel and sling the existing
bead to validator, release the PM claim, read back the route and labels,
check claimability through `gc actual-factory ready-visibility`, and send a
peek-verified context mail. This completes planning and handoff; the guard
itself remains open for implementation, review and the ordinary deploy gate.
