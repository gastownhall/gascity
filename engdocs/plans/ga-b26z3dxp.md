# Emit open provider options once

Work bead: ga-b26z3dxp. Goal class: bug. Priority remains P3.
Public report: [#10191](https://github.com/gastownhall/gascity/issues/10191).
Planning base: 72ea1ccb9349d1be71a5c1b73c8f8bc6f5f5ecf1.

A provider can pin a valid model outside the preset's listed choices through
args_append. The reported configuration leaves that model in literal arguments
and emits it again from option defaults. Codex refuses the repeated model flag,
preventing the session from starting. The reporter has a local workaround;
this plan preserves P3 and commissions the general configuration correction.

The report supplies the resolver values and Codex 0.169.0 error. PM inspected
the resolver and history, but ran no new runtime reproduction. Original
operating-system details and full launch logs were not supplied.

## One test-first scope

Route this same bead to the validator as needs-tests. Its regression tests and
implementation are one scope; the validator hands the same bead to the builder.
No duplicate implementation bead or artificial scheduling dependency is needed.

The work belongs to existing configuration normalization. Correct legal open
values supplied through args and args_append so they follow the same inference,
stripping and precedence contract as declared choices. Concrete helper changes
belong to the builder. No new user configuration field or provider interface is
needed.

The existing source and history define the contract:

- #9987 (c73383fca1c) preserves provider appends across agent overrides.
- #5658 establishes open model and effort options through FlagTemplate.
- specToResolved currently strips declared choice sequences from Args and
  ArgsAppend while sharing one inferred-defaults map.
- normalizeAgentArgs preserves the leaf agent's selected choices and refuses
  unsafe partial grouped-choice normalization.
- Command-string replacement already recognizes open option shapes.
- Open PR #9617 carries an older raw-append retention fix, not this open-value
  normalization correction.

Relevant source is internal/config/resolve.go, options.go and launch_command.go.
Existing coverage includes resolve_args_append_test.go, the precedence cases in
resolve_test.go, option tests and open-option platform guards. Read
internal/config/AGENTS.md and TESTING.md before implementation.

## Acceptance

1. Reproduce the supplied provider shape using an explicitly unlisted, legal
   model value, with args_append and matching option_defaults. Cover both an
   agent args override and no override. The normal resolver/options composition
   emits the model exactly once. Assert the selected EffectiveDefaults value,
   and that resolved literal Args/ArgsAppend do not retain that managed open
   option for a second emission.

2. A raw open value without an explicit matching default is inferred rather
   than lost. When raw arguments conflict with option_defaults, or a more
   specific provider, agent or request override selects another value, the
   winning value and emission count match the corresponding declared-choice
   case. Use the existing precedence tests as the authority rather than
   inventing a new merge order.

3. Cover provider args and args_append, direct and inherited provider layouts,
   legacy same-name overrides, and a rig-patched agent argument list. Preserve
   bespoke append arguments exactly once and in their existing order. Retain
   parent-append masking by a child's args and complete workspace.start_command
   replacement.

4. Preserve declared aliases, closed options, overlapping multi-flag choices,
   grouped-choice inference and the agent's unsafe-partial-group refusal.
   Cover a normal flag/value open template and an existing assignment-style
   template, or an equivalent synthetic schema exercising that existing shape.
   Missing, flag-looking, unresolved-template or platform-invalid values must
   retain existing validation/guard behavior; do not silently strip them and
   substitute a default.

5. Include a real RED before implementation. The new regression must fail
   against the pinned unmodified resolver for duplicate emission or missing
   inference. GREEN must name the actual tests run under Bazel. A mutation that
   disables the open-value normalization must make at least one new regression
   fail; restore the mutation before committing. No live model request is needed.

6. Run the complete configuration package and existing append, precedence,
   open-option and grouped-choice coverage. Filtered evidence includes verbose
   named PASS lines. Complete make check, hooks and the appropriate configured
   acceptance/integration checks for any changed launch behavior. Run
   make bazel-sync for changed imports or files. Retain platform-specific
   open-option guards and account for any native platform evidence required by
   the files actually changed.

7. Record the normalization invariant in the owning internal/config/AGENTS.md
   if its boundary changes. Keep this correction within existing APIs and
   current provider option semantics. Do not add a doctor feature, configuration
   knob, provider-specific model list or global flag deduplicator.

8. Complexity has zero growth against the pinned target merge base, or the
   deployment gate's pinned base. Leave engdocs/complexity-baseline.json alone.
   If that base is itself red, compare base and merge rows and require
   complexity-diff to print no new or regressed row and no deleted function
   that still exists. A red baseline by itself says nothing about this diff.

## Handoff and completion

Publish this plan on its own docs branch before releasing the PM claim. The
same work bead carries the full Build and Acceptance contract and public issue.
After the normal sling, read back its route and target-own readiness; report
admission, route, claimability and held work separately. Preserve any admission
deferral and let its ordinary redispatch contract run.

The bug stays open through validator, builder, review and deployment. The
implementation PR should close #10191; this plan PR only references it. A built
or reviewed change is not evidence of actual landing.

Reopen to the architect if existing tests demand conflicting precedence, the
correction requires a new configuration surface, or safe grouped-choice and
platform guards cannot be preserved. A duplicate-warning doctor feature remains
a separate product/design decision and is not required to restore exact-once
option emission.
