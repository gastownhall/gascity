---
title: Quickstart
description: Run three agents with one coding CLI and watch them work in the dashboard.
---

Two agents write a greeting script and its test in parallel. A third
runs both and writes a report. All three use one coding CLI and may
incur charges on your account.

**Finished the README?** [Run the team](#4-run-the-team) in the same
`~/my-city` and `~/hello-world` directories. If you used different names,
substitute them throughout.

**Starting here?** [Install Gas City](/getting-started/installation)
and have Git, Python 3 and a signed-in coding CLI ready. Use fresh
directories for this example.

## 1. Give Dolt your identity

Git needs an author for your commits. Dolt needs one to record the team's
work. Check your Git name and email first.

```bash
git config --global user.name
git config --global user.email
```

If either is missing, set it with `git config --global user.name "Your Name"`
or `git config --global user.email "you@example.com"` using your own details.
Then copy any missing values into Dolt.

```bash
[ -n "$(dolt config --global --get user.name)" ]  || dolt config --global --add user.name  "$(git config --global user.name)"
[ -n "$(dolt config --global --get user.email)" ] || dolt config --global --add user.email "$(git config --global user.email)"
```

## 2. Create a city

A **city** is the directory where you configure your team. Use the CLI
you're signed into. Replace `claude` with `codex` or `gemini` if needed.

```bash
gc init ~/my-city --template gascity --default-provider claude
```

The city starts in the background. Continue to step 3 even if you see
`Adopting sessions...`. If startup warnings persist, see
[Startup checks](/getting-started/troubleshooting#a-new-city-is-still-setting-up).

## 3. Add a rig

Gas City calls a registered project a **rig**. Make a throwaway Git
repository so the agents can write files without touching your own code.

```bash
mkdir ~/hello-world && cd ~/hello-world &&
  git init && git commit --allow-empty -m "initial commit" &&
  cd ~/my-city && gc rig add ~/hello-world
```

Continue only if `gc rig add` succeeded.

## 4. Run the team

A **formula** assigns each task to an agent. Give both writers the same
requirement so they can start together. Running `sh greet.sh Ada` should
print `Hello, Ada!`.

- `build` writes `greet.sh`.
- `test` writes `test-greet.sh` in parallel.
- `verify` waits for both files, runs the test and writes `RESULT.md`.

If you enabled split storage on 1.5.4, [check the roles pack](/getting-started/troubleshooting#the-writers-keep-reporting-issue-not-found)
before starting. Skip this check for a default 1.5.4 city.

Paste the whole block to save and run `hello-team`. If you chose
Codex or Gemini, change `hello-world/claude` on the last line to
`hello-world/codex` or `hello-world/gemini`. The `gascity` template supplies
the three roles.

```bash
cd ~/my-city && mkdir -p formulas &&
cat > formulas/hello-team.toml <<'TOML' &&
formula = "hello-team"
description = "Build and test a greeting together"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "build"
title = "Write greet.sh"
description = """
Write only greet.sh. Running sh greet.sh Ada must print \
Hello, Ada! followed by a newline. Do not commit."""
metadata = { "gc.run_target" = "gc.implementation-worker" }

[[steps]]
id = "test"
title = "Write a black-box test"
description = """
Write only test-greet.sh. It must run sh greet.sh Ada and \
check for exactly Hello, Ada! Exit nonzero on failure. \
Do not run it yet or commit."""
metadata = { "gc.run_target" = "gc.design-test-risk-reviewer" }

[[steps]]
id = "verify"
title = "Run the test and report the result"
needs = ["build", "test"]
description = """
Run sh test-greet.sh and check sh greet.sh Ada yourself. \
Write the commands, output, and PASS or FAIL to RESULT.md. \
Leave both scripts untouched."""
metadata = { "gc.run_target" = "gc.implementation-reviewer" }
TOML
gc sling hello-world/claude hello-team --formula
```

Look at `needs = ["build", "test"]`. That one line makes the reviewer
wait for both steps. Each `gc.run_target` names the agent for that step.

## 5. Check the result

Open the [dashboard](/getting-started/dashboard) link printed by `gc sling`.
Under **Formula Graph**, look for **Write greet.sh** and **Write a black-box
test**. Both can show `RUNNING` together. **Run the test and report the
result** stays `PENDING` until both writers show `DONE`.

If the page says "This run may still be being recorded" or "Loading formula
run.", refresh after a minute.
If all three agents show `DONE` but **Finalize workflow** stays `READY`,
[finish the run](/getting-started/troubleshooting#finalize-workflow-is-stuck).

<Accordion title="No dashboard link?">
  Find the ID in `Started workflow <ID>`. For the default city and port,
  replace `gcg-1025` in `http://127.0.0.1:8372/city/my-city/runs/gcg-1025`
  with your ID.
</Accordion>

Read the report and inspect both scripts.

```bash
cd ~/hello-world && cat RESULT.md greet.sh test-greet.sh
```

Then check the result yourself.

```bash
sh test-greet.sh && sh greet.sh Ada
```

Look for `PASS` in `RESULT.md` and `Hello, Ada!` in your terminal. A
completed run can still have a failing test. If the report says `FAIL`,
compare what `test-greet.sh` expects with what `greet.sh` prints.

## Give the team a second task

What should happen if you leave out the name? In
`~/my-city/formulas/hello-team.toml`, add one sentence to each step's
`description`, just before the closing `"""`.

- `build` — With no arguments, `sh greet.sh` must print `Hello, world!` followed by a newline.
- `test` — Also check that `sh greet.sh` with no arguments prints `Hello, world!`.
- `verify` — Run `sh greet.sh` without a name too and include both greetings in the report.

Keep `needs` as it is. Run just the launch command again so you don't
overwrite your edits. Use the same provider as before.

```bash
cd ~/my-city && gc sling hello-world/claude hello-team --formula
```

Open the new dashboard link. The previous report stays in the project
until the reviewer replaces it. Once the new run finishes, [check the
report and scripts](#5-check-the-result) again. Look for both greetings
in `RESULT.md`. In `~/hello-world`, run `sh greet.sh` to see `Hello, world!`.

[Write your own formula](/tutorials/05-formulas) or [explore the city and rig](/tutorials/01-cities-and-rigs#looking-inside).
To pause, run `gc stop ~/my-city`. Resume with `gc start ~/my-city`.
