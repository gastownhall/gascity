---
title: Quickstart
description: Run three agents with one coding CLI and watch them work in the dashboard.
---

Two agents work in the same sample repository. One writes a greeting script
while the other writes its test. A third agent waits for both, runs the test
and saves a report.

Start with [Gas City installed](/getting-started/installation), Python 3 and
one signed-in coding CLI. All three agents use your account and may incur
charges. If you followed the README, [run the team](#4-run-the-team) in the
same city and rig.

<Tip>
Oh My Zsh's `git` plugin defines a `gc` alias for `git commit --verbose`. If
`gc version` or `gc init` opens git commit instead of Gas City, use
`command gc ...` temporarily and remove the alias after Oh My Zsh loads.
See [Troubleshooting](/getting-started/troubleshooting#oh-my-zsh-git-plugin-hides-gc).
</Tip>

## 1. Give Dolt your identity

Gas City stores work as beads in Dolt, and Dolt needs an author. `gc init`
stops with "startup is blocked by Dolt author identity" without one.

Git needs an identity for the initial commit in step 3.
If `git config --global user.name` or `git config --global user.email`
prints nothing, set it with `git config --global user.name "Your Name"` or
`git config --global user.email "you@example.com"`, using your own name and
email.

Copy your Git identity into Dolt wherever Dolt's name or email is missing
or empty.

```bash
[ -n "$(dolt config --global --get user.name)" ]  || dolt config --global --add user.name  "$(git config --global user.name)"
[ -n "$(dolt config --global --get user.email)" ] || dolt config --global --add user.email "$(git config --global user.email)"
```

## 2. Create a city

Use the provider you're signed into. For Codex or Gemini, replace `claude`
with `codex` or `gemini`.

```bash
gc init ~/my-city --template gascity --default-provider claude
```

`gc init` creates the city directory, registers it with the supervisor and
starts the orchestrator. The dashboard is at `http://127.0.0.1:8372/`.

Continue while the city starts. If `gc status` shows partial results or the
dashboard says "run projection is warming", give it a minute. For persistent
warnings see [A new city is still setting up](/getting-started/troubleshooting#a-new-city-is-still-setting-up).

## 3. Add a rig

Start with a new directory. This formula edits the repository directly.

```bash
mkdir ~/hello-world && cd ~/hello-world &&
  git init && git commit --allow-empty -m "initial commit" &&
  cd ~/my-city && gc rig add ~/hello-world
```

A **rig** is a project registered with the city. Check that `gc rig add`
succeeded before continuing.

## 4. Run the team

Paste this block to create and launch `hello-team`. If you chose Codex or
Gemini, change the last line to target `hello-world/codex` or
`hello-world/gemini`. The `gascity` template supplies all three roles.

```bash
cd ~/my-city
mkdir -p formulas
cat > formulas/hello-team.toml <<'TOML'
formula = "hello-team"
description = "Build and test a greeting together"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "build"
title = "Write greet.sh"
description = "Write only greet.sh. Running sh greet.sh Ada must print Hello, Ada! followed by a newline. Do not commit."
metadata = { "gc.run_target" = "gc.implementation-worker" }

[[steps]]
id = "test"
title = "Write a black-box test"
description = "Write only test-greet.sh. It must run sh greet.sh Ada and check for exactly Hello, Ada! Exit nonzero on failure. Do not run it yet or commit."
metadata = { "gc.run_target" = "gc.design-test-risk-reviewer" }

[[steps]]
id = "verify"
title = "Run the test and report the result"
needs = ["build", "test"]
description = "Run sh test-greet.sh and check sh greet.sh Ada yourself. Write the commands, output, and PASS or FAIL to RESULT.md. Leave both scripts untouched."
metadata = { "gc.run_target" = "gc.implementation-reviewer" }
TOML
gc sling hello-world/claude hello-team --formula
```

Each `gc.run_target` picks a different agent. The first two steps can run
at the same time because neither depends on the other. The reviewer's
`needs = ["build", "test"]` makes it wait for both. To reuse this pattern,
change the descriptions and keep the file names consistent across steps.

## 5. Check the result

Open the `Dashboard:` link printed by `gc sling`. If it's missing, take the
ID from `Started workflow <ID>` and substitute it in the default URL.

```text
Dashboard: http://127.0.0.1:8372/city/my-city/runs/gcg-1025
```

Watch `build` and `test` finish before `verify` starts. Gas City adds a
final step to close the run. If only that step stays open, see
[Finalize workflow is stuck](/getting-started/troubleshooting#finalize-workflow-is-stuck).

Read the report and check the result yourself. Review the generated scripts
before running them.

```bash
cd ~/hello-world
cat RESULT.md
cat greet.sh test-greet.sh
```

```bash
sh test-greet.sh && sh greet.sh Ada
```

Expect a passing test and `Hello, Ada!`. A completed run means the reviewer
finished, even if it reported a failure. If the result differs, compare
`RESULT.md` with the two scripts.

Explore the [city and rig](/tutorials/01-cities-and-rigs#looking-inside)
or [write your own formula](/tutorials/05-formulas). To pause, run
`gc stop ~/my-city`. Resume with `gc start ~/my-city`.
