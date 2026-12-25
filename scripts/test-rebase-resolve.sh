#!/usr/bin/env bash
#
# test-rebase-resolve.sh — unit tests for the deployer's bounded self-rebase
# feature (bead ga-gcy0cd; architecture ga-h7hnpt FR-5/FR-6). Three layers:
#
#   1. Conflict-resolution logic (scripts/rebase-resolve-lib.sh) exercised
#      against real temp git repos: identical → take one, disjoint/one-side
#      addition → keep, both-add-tests → keep both, real code conflict →
#      refuse. These cases are PORTED from
#      packs/maintainer-pr-review/tests/test-rebase-resolve.sh because the
#      classifier functions under test
#      (is_additive_keepboth_path/resolve_conflict_markers_in_file/
#      attempt_trivial_conflict_resolution) are themselves a byte-identical
#      ported copy — see scripts/rebase-resolve-lib.sh's header.
#   2. attempt_bounded_self_rebase (new driver, not present in the mpr copy):
#      clean fast-forward → succeeds; trivial conflict shape → resolves and
#      succeeds; non-trivial conflict → refuses, branch left untouched;
#      guard rails (protected branch, wrong branch checked out, dirty tree,
#      already-ancestor no-op); a stale remote lease is rejected (proving
#      --force-with-lease semantics are actually active, not a bare
#      --force).
#   3. Static guards: the new file's push must use --force-with-lease and
#      must never use a bare --force.
#
# No network, no gh, no models. Pure git + the lib.

set -uo pipefail

TEST_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LIB="$TEST_DIR/rebase-resolve-lib.sh"

# shellcheck source=../scripts/rebase-resolve-lib.sh disable=SC1091
. "$LIB"

pass=0; fail=0
record_pass() { echo "  ok   $1"; pass=$((pass + 1)); }
record_fail() { echo "  FAIL $1 — $2"; fail=$((fail + 1)); }

# Deterministic, hermetic git identity for the temp repos.
export GIT_AUTHOR_NAME="Test Author" GIT_AUTHOR_EMAIL="author@example.com"
export GIT_COMMITTER_NAME="Test Deployer" GIT_COMMITTER_EMAIL="deployer@example.com"
export GIT_CONFIG_NOSYSTEM=1

# This suite tests rebase conflict resolution, not the pre-push bead
# ownership/staleness guard (ga-fip9ps.1, its own suite:
# test-push-ownership-guard.sh). attempt_bounded_self_rebase now calls that
# guard immediately before its --force-with-lease push; disable it here so
# these tests stay hermetic instead of making a live bd/network call against
# this shell's real $GC_AGENT.
export POG_DISABLE=1
unset GIT_DIR GIT_WORK_TREE 2>/dev/null || true

# new_repo: create an isolated git repo in a fresh tmpdir, print its path.
new_repo() {
    local d
    d="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-test.XXXXXX")"
    git -C "$d" init -q -b main
    git -C "$d" config commit.gpgsign false
    printf '%s' "$d"
}

# make_conflict_repo <file> <base_content> <ours_content> <theirs_content>
#
# Builds main with <base_content> in <file>, branches `feature` from it, makes
# `feature` set the file to <ours_content>, advances main to <theirs_content>,
# then checks out feature and rebases it onto main — leaving the working tree
# mid-rebase with a conflict in <file>. Echoes the repo path.
make_conflict_repo() {
    local file="$1" base="$2" ours="$3" theirs="$4" style="${5:-merge}"
    local d; d="$(new_repo)"
    (
        cd "$d" || exit 1
        mkdir -p "$(dirname "$file")"
        printf '%s' "$base" > "$file"
        git add -A && git commit -qm "base"
        git checkout -q -b feature
        printf '%s' "$ours" > "$file"
        git add -A && git commit -qm "feature change"
        git checkout -q main
        printf '%s' "$theirs" > "$file"
        git add -A && git commit -qm "main change"
        git checkout -q feature
        git -c merge.conflictStyle="$style" rebase main >/dev/null 2>&1 || true
    )
    printf '%s' "$d"
}

# in_conflict <repo>: 0 if the repo currently has unmerged paths.
in_conflict() {
    [[ -n "$(git -C "$1" ls-files --unmerged 2>/dev/null)" ]]
}

# has_markers <repo>: 0 if any tracked file still has conflict markers.
has_markers() {
    [[ -n "$(git -C "$1" -c core.pager=cat grep -lE '^(<<<<<<< |=======$|>>>>>>> )' -- . 2>/dev/null)" ]]
}

# materialize_markers <file>: turn the placeholder lines a fixture heredoc
# holds (`@OURS <label>`, `@BASE <label>`, `@SEP`, `@THEIRS <label>`) into real
# conflict markers. Tracked text must never hold a column-1 marker: the lib's
# repo-wide `git grep` marker nets would match this script and answer rc=12 to
# every bounded self-rebase (ga-99czjsz4; TestRebaseResolveLibHolds...).
materialize_markers() {
    local f="$1" lt eq gt pipe
    lt="$(printf '<%.0s' 1 2 3 4 5 6 7)"
    eq="$(printf '=%.0s' 1 2 3 4 5 6 7)"
    gt="$(printf '>%.0s' 1 2 3 4 5 6 7)"
    pipe="$(printf '|%.0s' 1 2 3 4 5 6 7)"
    sed -e "s/^@OURS /$lt /" -e "s/^@BASE /$pipe /" -e "s/^@SEP\$/$eq/" \
        -e "s/^@THEIRS /$gt /" "$f" > "$f.mk" && mv -f "$f.mk" "$f"
}

# write_conflict_file <path> <ours_block> <theirs_block>
write_conflict_file() {
    local path="$1" ours="$2" theirs="$3"
    {
        echo "unchanged top"
        echo "<<<<<<< HEAD"
        [[ -n "$ours" ]] && printf '%s\n' "$ours"
        echo "======="
        [[ -n "$theirs" ]] && printf '%s\n' "$theirs"
        echo ">>>>>>> branch"
        echo "unchanged bottom"
    } > "$path"
}

# ---------------------------------------------------------------------------
# is_additive_keepboth_path classification (ported — see file header)
# ---------------------------------------------------------------------------

test_additive_path_classification() {
    local p
    for p in \
        "packs/foo/tests/test-bar.sh" \
        "src/widget_test.go" \
        "app/components/Button.test.tsx" \
        "spec/models/user_spec.rb" \
        "docs/usage.md" \
        "README.md" \
        "CHANGELOG.md" \
        "testdata/golden/out.txt" \
        "internal/fixtures/sample.json" \
        "x/__snapshots__/View.snap" \
        "pkg/foo_test.py" \
        "test_helpers.py" \
        "e2e/login.spec.ts"
    do
        if ! is_additive_keepboth_path "$p"; then
            record_fail "additive-path/$p" "expected additive, got non-additive"
            return
        fi
    done
    for p in \
        "src/main.go" \
        "internal/server/handler.py" \
        "app/components/Button.tsx" \
        "lib/parser.rb" \
        "cmd/gc/main.go" \
        "Makefile" \
        "scripts/deploy.sh"
    do
        if is_additive_keepboth_path "$p"; then
            record_fail "additive-path/$p" "expected NON-additive (source), got additive"
            return
        fi
    done
    record_pass "additive-path classification (tests/docs/fixtures yes; source no)"
}

# ---------------------------------------------------------------------------
# resolve_conflict_markers_in_file — direct unit cases (no git needed)
# ---------------------------------------------------------------------------

test_resolve_identical_takes_one() {
    local f; f="$(mktemp)"
    write_conflict_file "$f" "same line" "same line"
    if resolve_conflict_markers_in_file "$f" 0; then
        if [[ "$(grep -c '^same line$' "$f")" == "1" ]] && ! grep -q '^<<<<<<< ' "$f"; then
            record_pass "resolve/identical-takes-one"
        else
            record_fail "resolve/identical-takes-one" "content: $(tr '\n' '|' < "$f")"
        fi
    else
        record_fail "resolve/identical-takes-one" "returned non-zero (rc=$?)"
    fi
    rm -f "$f"
}

test_resolve_one_side_empty_takes_nonempty() {
    local f; f="$(mktemp)"
    write_conflict_file "$f" "" "added by theirs"
    if resolve_conflict_markers_in_file "$f" 0; then
        if grep -q '^added by theirs$' "$f" && ! grep -q '^<<<<<<< ' "$f"; then
            record_pass "resolve/one-side-empty-takes-nonempty"
        else
            record_fail "resolve/one-side-empty-takes-nonempty" "content: $(tr '\n' '|' < "$f")"
        fi
    else
        record_fail "resolve/one-side-empty-takes-nonempty" "returned non-zero (rc=$?)"
    fi
    rm -f "$f"
}

test_resolve_both_add_refused_when_not_allowed() {
    local f; f="$(mktemp)"
    write_conflict_file "$f" "ours_code()" "theirs_code()"
    if resolve_conflict_markers_in_file "$f" 0; then
        record_fail "resolve/both-add-refused-source" "should have refused, but resolved"
    else
        if grep -q '^<<<<<<< ' "$f"; then
            record_pass "resolve/both-add-refused-source (markers left intact)"
        else
            record_fail "resolve/both-add-refused-source" "refused but mutated file"
        fi
    fi
    rm -f "$f"
}

test_resolve_both_add_kept_when_allowed() {
    local f; f="$(mktemp)"
    write_conflict_file "$f" "func TestA(t *testing.T) {}" "func TestB(t *testing.T) {}"
    if resolve_conflict_markers_in_file "$f" 1; then
        if grep -q 'TestA' "$f" && grep -q 'TestB' "$f" && ! grep -q '^<<<<<<< ' "$f"; then
            record_pass "resolve/both-add-kept-when-allowed (union keeps both)"
        else
            record_fail "resolve/both-add-kept-when-allowed" "content: $(tr '\n' '|' < "$f")"
        fi
    else
        record_fail "resolve/both-add-kept-when-allowed" "returned non-zero (rc=$?)"
    fi
    rm -f "$f"
}

test_resolve_malformed_markers_refused() {
    local f; f="$(mktemp)"
    {
        echo "<<<<<<< HEAD"
        echo "ours"
        echo "======="
        echo "theirs"
    } > "$f"
    if resolve_conflict_markers_in_file "$f" 1; then
        record_fail "resolve/malformed-refused" "should have refused malformed markers"
    else
        record_pass "resolve/malformed-refused"
    fi
    rm -f "$f"
}

# ---------------------------------------------------------------------------
# attempt_trivial_conflict_resolution — against real git rebases (ported)
# ---------------------------------------------------------------------------

test_git_disjoint_keepboth_source() {
    local d
    d="$(make_conflict_repo "src/app.go" \
        $'package app\n\nfunc A() {}\nfunc B() {}\nfunc C() {}\n' \
        $'package app\n\n// added by feature\nfunc A() {}\nfunc B() {}\nfunc C() {}\n' \
        $'package app\n\nfunc A() {}\nfunc B() {}\nfunc C() {}\n\n// added by main\n')"
    if in_conflict "$d"; then
        if ! ( cd "$d" && attempt_trivial_conflict_resolution ); then
            record_fail "git/disjoint-keepboth-source" "resolver refused a trivially-disjoint conflict (rc=$?)"
            rm -rf "$d"; return
        fi
    fi
    if ! has_markers "$d" \
       && grep -q 'added by feature' "$d/src/app.go" \
       && grep -q 'added by main' "$d/src/app.go"; then
        record_pass "git/disjoint-keepboth-source (both disjoint additions kept)"
    else
        record_fail "git/disjoint-keepboth-source" "markers or content wrong: $(tr '\n' '|' < "$d/src/app.go")"
    fi
    rm -rf "$d"
}

test_git_one_side_empty_resolves() {
    local d; d="$(new_repo)"
    (
        cd "$d" || exit 1
        printf 'package app\nfunc Keep() {}\n' > app.go
        git add -A && git commit -qm base
        git checkout -q -b feature
        printf 'package app\nfunc Keep() {}\n' > app.go
        git commit -q --allow-empty -am "feature no-op touch"
        git checkout -q main
        printf 'package app\nfunc Keep() {}\nfunc MainOnly() {}\n' > app.go
        git add -A && git commit -qm "main adds MainOnly"
        git checkout -q feature
        git rebase main >/dev/null 2>&1 || true
    )
    if in_conflict "$d"; then
        if ! ( cd "$d" && attempt_trivial_conflict_resolution ); then
            record_fail "git/one-side-empty-resolves" "resolver refused a one-side-empty conflict (rc=$?)"
            rm -rf "$d"; return
        fi
    fi
    if ! has_markers "$d" && grep -q 'MainOnly' "$d/app.go"; then
        record_pass "git/one-side-empty-resolves (non-empty side kept, no markers)"
    else
        record_fail "git/one-side-empty-resolves" "content: $(tr '\n' '|' < "$d/app.go")"
    fi
    rm -rf "$d"
}

test_git_both_add_tests_keepboth() {
    local d
    d="$(make_conflict_repo "pkg/widget_test.go" \
        $'package widget\n' \
        $'package widget\n\nfunc TestFeatureA(t *testing.T) { /* a */ }\n' \
        $'package widget\n\nfunc TestFeatureB(t *testing.T) { /* b */ }\n')"
    if ! in_conflict "$d"; then
        record_fail "git/both-add-tests-keepboth" "rebase did not produce a conflict to test"
        rm -rf "$d"; return
    fi
    if ( cd "$d" && attempt_trivial_conflict_resolution ); then
        if ! has_markers "$d" \
           && grep -q 'TestFeatureA' "$d/pkg/widget_test.go" \
           && grep -q 'TestFeatureB' "$d/pkg/widget_test.go"; then
            record_pass "git/both-add-tests-keepboth (test file → union keeps both)"
        else
            record_fail "git/both-add-tests-keepboth" "content: $(tr '\n' '|' < "$d/pkg/widget_test.go")"
        fi
    else
        record_fail "git/both-add-tests-keepboth" "resolver refused both-add on a test file (rc=$?)"
    fi
    rm -rf "$d"
}

test_git_identical_take_one() {
    local d
    d="$(make_conflict_repo "src/app.go" \
        $'package app\n\nconst X = 1\n' \
        $'package app\n\nconst X = 2\n' \
        $'package app\n\nconst X = 2\n')"
    if in_conflict "$d"; then
        if ( cd "$d" && attempt_trivial_conflict_resolution ) \
           && ! has_markers "$d" \
           && [[ "$(grep -c 'const X = 2' "$d/src/app.go")" == "1" ]]; then
            record_pass "git/identical-take-one (single copy, no markers)"
        else
            record_fail "git/identical-take-one" "content: $(tr '\n' '|' < "$d/src/app.go")"
        fi
    else
        record_pass "git/identical-take-one (git auto-merged identical change)"
    fi
    rm -rf "$d"
}

test_git_real_conflict_refused() {
    local d
    d="$(make_conflict_repo "src/app.go" \
        $'package app\n\nconst Timeout = 10\n' \
        $'package app\n\nconst Timeout = 30\n' \
        $'package app\n\nconst Timeout = 60\n')"
    if ! in_conflict "$d"; then
        record_fail "git/real-conflict-refused" "rebase did not produce a conflict to test"
        rm -rf "$d"; return
    fi
    if ( cd "$d" && attempt_trivial_conflict_resolution ); then
        record_fail "git/real-conflict-refused" "resolver wrongly resolved a real semantic conflict"
    else
        if has_markers "$d"; then
            record_pass "git/real-conflict-refused (refused; markers intact for abort)"
        else
            record_fail "git/real-conflict-refused" "refused but markers gone"
        fi
    fi
    rm -rf "$d"
}

test_git_delete_modify_refused() {
    local d; d="$(new_repo)"
    (
        cd "$d" || exit 1
        printf 'package app\nfunc Old() {}\n' > app.go
        git add -A && git commit -qm base
        git checkout -q -b feature
        printf 'package app\nfunc Old() { /* feature edit */ }\n' > app.go
        git add -A && git commit -qm "feature edits app.go"
        git checkout -q main
        git rm -q app.go && git commit -qm "main deletes app.go"
        git checkout -q feature
        git rebase main >/dev/null 2>&1 || true
    )
    if ! in_conflict "$d"; then
        record_fail "git/delete-modify-refused" "rebase did not produce a delete/modify conflict"
        rm -rf "$d"; return
    fi
    if ( cd "$d" && attempt_trivial_conflict_resolution ); then
        record_fail "git/delete-modify-refused" "resolver wrongly resolved a delete/modify conflict"
    else
        record_pass "git/delete-modify-refused (structural conflict routed)"
    fi
    rm -rf "$d"
}

# ---------------------------------------------------------------------------
# Static guards on THIS pack's copy of the lib (new file, new assertions).
# ---------------------------------------------------------------------------

test_push_never_bare_force() {
    local bad
    bad="$(grep -nE 'git push .*--force([^-]|$)' "$LIB" | grep -v -- '--force-with-lease' || true)"
    if [[ -n "$bad" ]]; then
        record_fail "push/no-bare-force" "bare --force push found: $bad"
    else
        record_pass "push/no-bare-force (no bare --force anywhere in the deployer copy)"
    fi
}

test_bounded_rebase_uses_force_with_lease() {
    # SC2016 intentional: literal-text search of rebase-resolve-lib.sh source.
    # shellcheck disable=SC2016
    if grep -qE 'git push "\$lease_arg" origin "\$branch"' "$LIB" \
        && grep -qE '^\s*lease_arg="--force-with-lease=\$branch:\$expected_remote_sha"' "$LIB"; then
        record_pass "push/bounded-rebase-force-with-lease"
    else
        record_fail "push/bounded-rebase-force-with-lease" "attempt_bounded_self_rebase's push is not the explicit-value --force-with-lease form"
    fi
}

# ---------------------------------------------------------------------------
# attempt_bounded_self_rebase — new deployer-specific driver.
#
# new_bare_remote: an isolated bare repo standing in for `origin`.
# new_clone_with_branches: clones <remote>, ensures both main and <branch>
# exist as local branches tracking origin, leaves <branch> checked out.
# ---------------------------------------------------------------------------

new_bare_remote() {
    local d
    d="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-remote.XXXXXX")"
    git init -q --bare -b main "$d"
    printf '%s' "$d"
}

# remote_sha <remote> <ref>: current SHA of <ref> on the bare remote, or empty.
remote_sha() {
    git -C "$1" rev-parse --verify -q "$2" 2>/dev/null || true
}

test_bounded_rebase_protected_branch_refused() {
    local d; d="$(new_repo)"
    local rc
    ( cd "$d" && attempt_bounded_self_rebase main main >/dev/null 2>&1 ); rc=$?
    if [[ $rc -eq 10 ]]; then
        record_pass "bounded/protected-branch-refused (main refused, rc=10)"
    else
        record_fail "bounded/protected-branch-refused" "expected rc=10, got rc=$rc"
    fi
    rm -rf "$d"
}

test_bounded_rebase_wrong_branch_refused() {
    local d; d="$(new_repo)"
    (
        cd "$d" || exit 1
        printf 'base\n' > f.txt; git add -A; git commit -qm base
        git checkout -q -b feature
    )
    local rc
    # cwd is checked out to `feature`, but we ask to rebase `other`.
    ( cd "$d" && attempt_bounded_self_rebase other main >/dev/null 2>&1 ); rc=$?
    if [[ $rc -eq 10 ]]; then
        record_pass "bounded/wrong-branch-refused (mismatched checkout, rc=10)"
    else
        record_fail "bounded/wrong-branch-refused" "expected rc=10, got rc=$rc"
    fi
    rm -rf "$d"
}

test_bounded_rebase_dirty_tree_refused() {
    local d; d="$(new_repo)"
    (
        cd "$d" || exit 1
        printf 'base\n' > f.txt; git add -A; git commit -qm base
        git checkout -q -b feature
        echo "uncommitted" >> f.txt
    )
    local rc
    ( cd "$d" && attempt_bounded_self_rebase feature main >/dev/null 2>&1 ); rc=$?
    if [[ $rc -eq 10 ]]; then
        record_pass "bounded/dirty-tree-refused (rc=10)"
    else
        record_fail "bounded/dirty-tree-refused" "expected rc=10, got rc=$rc"
    fi
    rm -rf "$d"
}

test_bounded_rebase_noop_when_already_ancestor() {
    local remote work
    remote="$(new_bare_remote)"
    work="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-work.XXXXXX")"
    (
        cd "$remote" || exit 1
        # populate main via a throwaway working clone (bare repos have no worktree).
        :
    )
    local seed; seed="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-seed.XXXXXX")"
    git clone -q "$remote" "$seed" 2>/dev/null
    (
        cd "$seed" || exit 1
        git config commit.gpgsign false
        printf 'base\n' > f.txt; git add -A; git commit -qm base
        git push -q origin main
    )
    git clone -q "$remote" "$work"
    (
        cd "$work" || exit 1
        git config commit.gpgsign false
        git checkout -q -b feature
        echo "feature-only" >> f.txt; git add -A; git commit -qm "feature ahead of main"
    )
    local output rc
    output="$(cd "$work" && attempt_bounded_self_rebase feature main 2>&1)"; rc=$?
    if [[ $rc -eq 20 ]]; then
        # No push should have happened: remote has no `feature` ref at all.
        if [[ -z "$(remote_sha "$remote" refs/heads/feature)" ]]; then
            record_pass "bounded/noop-already-ancestor (rc=20, no push attempted)"
        else
            record_fail "bounded/noop-already-ancestor" "rc=20 but remote gained a feature ref unexpectedly"
        fi
    else
        record_fail "bounded/noop-already-ancestor" "expected rc=20, got rc=$rc, output: $output"
    fi
    rm -rf "$remote" "$work" "$seed"
}

# Bead-required case 1: clean fast-forward (no conflict) -> rebase succeeds.
test_bounded_rebase_clean_fastforward_succeeds() {
    local remote work
    remote="$(new_bare_remote)"
    local seed; seed="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-seed.XXXXXX")"
    git clone -q "$remote" "$seed" 2>/dev/null
    (
        cd "$seed" || exit 1
        git config commit.gpgsign false
        printf 'base\n' > f.txt; git add -A; git commit -qm base
        git push -q origin main
        git checkout -q -b feature
        printf 'feature file\n' > feature.txt; git add -A; git commit -qm "feature adds feature.txt"
        git push -q origin feature
        git checkout -q main
        printf 'main file\n' > main-only.txt; git add -A; git commit -qm "main adds main-only.txt"
        git push -q origin main
    )
    work="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-work.XXXXXX")"
    git clone -q "$remote" "$work"
    (
        cd "$work" || exit 1
        git config commit.gpgsign false
        git checkout -q feature
    )
    local before_local output rc
    before_local="$(git -C "$work" rev-parse HEAD)"
    output="$(cd "$work" && attempt_bounded_self_rebase feature main 2>&1)"; rc=$?
    if [[ $rc -ne 0 ]]; then
        record_fail "bounded/clean-fastforward-succeeds" "expected rc=0, got rc=$rc, output: $output"
        rm -rf "$remote" "$work" "$seed"; return
    fi
    local before_sha after_sha
    before_sha="$(printf '%s\n' "$output" | sed -n 's/^BEFORE_SHA=//p')"
    after_sha="$(printf '%s\n' "$output" | sed -n 's/^AFTER_SHA=//p')"
    local remote_after local_after
    remote_after="$(remote_sha "$remote" refs/heads/feature)"
    local_after="$(git -C "$work" rev-parse HEAD)"
    if [[ "$before_sha" == "$before_local" \
          && -n "$after_sha" && "$after_sha" != "$before_sha" \
          && "$remote_after" == "$after_sha" \
          && "$local_after" == "$after_sha" \
          && -f "$work/main-only.txt" && -f "$work/feature.txt" ]]; then
        record_pass "bounded/clean-fastforward-succeeds (rc=0, pushed, both files present)"
    else
        record_fail "bounded/clean-fastforward-succeeds" \
            "before_sha=$before_sha before_local=$before_local after_sha=$after_sha remote_after=$remote_after local_after=$local_after"
    fi
    rm -rf "$remote" "$work" "$seed"
}

# Bead-required case 2: trivial conflict shape -> resolves and succeeds.
test_bounded_rebase_trivial_conflict_resolves_and_succeeds() {
    local remote work seed
    remote="$(new_bare_remote)"
    seed="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-seed.XXXXXX")"
    git clone -q "$remote" "$seed" 2>/dev/null
    (
        cd "$seed" || exit 1
        git config commit.gpgsign false
        mkdir -p pkg
        printf 'package widget\n' > pkg/widget_test.go
        git add -A && git commit -qm base
        git push -q origin main
        git checkout -q -b feature
        printf 'package widget\n\nfunc TestFeatureA(t *testing.T) { /* a */ }\n' > pkg/widget_test.go
        git add -A && git commit -qm "feature adds TestFeatureA"
        git push -q origin feature
        git checkout -q main
        printf 'package widget\n\nfunc TestFeatureB(t *testing.T) { /* b */ }\n' > pkg/widget_test.go
        git add -A && git commit -qm "main adds TestFeatureB"
        git push -q origin main
    )
    work="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-work.XXXXXX")"
    git clone -q "$remote" "$work"
    ( cd "$work" && git config commit.gpgsign false && git checkout -q feature )
    local output rc
    output="$(cd "$work" && attempt_bounded_self_rebase feature main 2>&1)"; rc=$?
    if [[ $rc -ne 0 ]]; then
        record_fail "bounded/trivial-conflict-resolves" "expected rc=0, got rc=$rc, output: $output"
        rm -rf "$remote" "$work" "$seed"; return
    fi
    local remote_after local_after
    remote_after="$(remote_sha "$remote" refs/heads/feature)"
    local_after="$(git -C "$work" rev-parse HEAD)"
    if [[ "$remote_after" == "$local_after" ]] \
       && ! has_markers "$work" \
       && grep -q 'TestFeatureA' "$work/pkg/widget_test.go" \
       && grep -q 'TestFeatureB' "$work/pkg/widget_test.go"; then
        record_pass "bounded/trivial-conflict-resolves (both-add union resolved, pushed)"
    else
        record_fail "bounded/trivial-conflict-resolves" \
            "remote_after=$remote_after local_after=$local_after content: $(tr '\n' '|' < "$work/pkg/widget_test.go")"
    fi
    rm -rf "$remote" "$work" "$seed"
}

# Bead-required case 3: non-trivial/real conflict -> classifier correctly
# refuses, falls back to route-to-builder untouched (no push, branch
# restored to its pre-call state).
test_bounded_rebase_real_conflict_refused_untouched() {
    local remote work seed
    remote="$(new_bare_remote)"
    seed="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-seed.XXXXXX")"
    git clone -q "$remote" "$seed" 2>/dev/null
    (
        cd "$seed" || exit 1
        git config commit.gpgsign false
        printf 'package app\nconst Timeout = 10\n' > app.go
        git add -A && git commit -qm base
        git push -q origin main
        git checkout -q -b feature
        printf 'package app\nconst Timeout = 30\n' > app.go
        git add -A && git commit -qm "feature: 30"
        git push -q origin feature
        git checkout -q main
        printf 'package app\nconst Timeout = 60\n' > app.go
        git add -A && git commit -qm "main: 60"
        git push -q origin main
    )
    work="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-work.XXXXXX")"
    git clone -q "$remote" "$work"
    ( cd "$work" && git config commit.gpgsign false && git checkout -q feature )
    local before_local remote_before
    before_local="$(git -C "$work" rev-parse HEAD)"
    remote_before="$(remote_sha "$remote" refs/heads/feature)"

    local output rc
    output="$(cd "$work" && attempt_bounded_self_rebase feature main 2>&1)"; rc=$?

    local after_local remote_after
    after_local="$(git -C "$work" rev-parse HEAD)"
    remote_after="$(remote_sha "$remote" refs/heads/feature)"

    if [[ $rc -eq 12 \
          && "$after_local" == "$before_local" \
          && "$remote_after" == "$remote_before" \
          && -z "$(git -C "$work" status --porcelain 2>/dev/null)" ]] \
       && ! has_markers "$work"; then
        record_pass "bounded/real-conflict-refused-untouched (rc=12, branch and remote unchanged, no markers)"
    else
        record_fail "bounded/real-conflict-refused-untouched" \
            "rc=$rc before_local=$before_local after_local=$after_local remote_before=$remote_before remote_after=$remote_after output=$output"
    fi
    rm -rf "$remote" "$work" "$seed"
}

# Regression (ga-nlvpzq / ga-vzckwr round 10): an ADDITIVE-BOTH hunk on an
# allowlisted _test.go path where naive ours-then-theirs concatenation
# produces syntactically INVALID Go (two unclosed "if" opens sharing one
# trailing "}") must never be certified as a successful resolution: the
# helper must either refuse (rc=12, branch and remote left exactly as before,
# no push) or produce a result that is valid Go. This case pins the
# UNBALANCED shape only (the parse check). The balanced shapes, where the
# union parses but redeclares a name, are the next two cases below
# (same-line rewrite and same-named top-level func), and the check that
# catches them is documented in rebase-resolve-lib.sh's header.
test_bounded_rebase_additive_both_invalid_go_never_certified() {
    local remote work seed
    remote="$(new_bare_remote)"
    seed="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-seed.XXXXXX")"
    git clone -q "$remote" "$seed" 2>/dev/null
    (
        cd "$seed" || exit 1
        git config commit.gpgsign false
        mkdir -p scripts
        cat > scripts/runtime_tmux_manifest_test.go <<'GOEOF'
package scripts

import "testing"

func TestRuntimeTmuxManifestSixShardsPartitionInventoryExactlyOnce(t *testing.T) {
	manifest := buildManifest()
	if got, want := len(manifest), 6; got != want {
		t.Fatalf("manifest length = %d, want %d", got, want)
	}
}
GOEOF
        git add -A && git commit -qm base
        git push -q origin main
        git checkout -q -b feature
        cat > scripts/runtime_tmux_manifest_test.go <<'GOEOF'
package scripts

import "testing"

func TestRuntimeTmuxManifestSixShardsPartitionInventoryExactlyOnce(t *testing.T) {
	manifest := buildManifest()
	wantShardCounts := []int{2, 2, 2}
	if got, want := len(manifest), len(wantShardCounts)*3; got != want {
		t.Fatalf("manifest length = %d, want %d", got, want)
	}
}
GOEOF
        git add -A && git commit -qm "feature adds six-shard assertion"
        git push -q origin feature
        git checkout -q main
        cat > scripts/runtime_tmux_manifest_test.go <<'GOEOF'
package scripts

import "testing"

func TestRuntimeTmuxManifestSixShardsPartitionInventoryExactlyOnce(t *testing.T) {
	manifest := buildManifest()
	wantShardCounts := []int{3, 3, 3, 3}
	if got, want := len(manifest), len(wantShardCounts)+2; got != want {
		t.Fatalf("manifest length = %d, want %d", got, want)
	}
}
GOEOF
        git add -A && git commit -qm "main adds independent shard-count assertion"
        git push -q origin main
    )
    work="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-work.XXXXXX")"
    git clone -q "$remote" "$work"
    ( cd "$work" && git config commit.gpgsign false && git checkout -q feature )

    local before_local remote_before
    before_local="$(git -C "$work" rev-parse HEAD)"
    remote_before="$(remote_sha "$remote" refs/heads/feature)"

    local output rc
    output="$(cd "$work" && attempt_bounded_self_rebase feature main 2>&1)"; rc=$?

    if [[ $rc -eq 12 ]]; then
        local after_local remote_after
        after_local="$(git -C "$work" rev-parse HEAD)"
        remote_after="$(remote_sha "$remote" refs/heads/feature)"
        if [[ "$after_local" == "$before_local" && "$remote_after" == "$remote_before" ]] \
           && ! has_markers "$work"; then
            record_pass "bounded/additive-both-invalid-go-never-certified (rc=12, refused, branch/remote untouched)"
        else
            record_fail "bounded/additive-both-invalid-go-never-certified" \
                "rc=12 but branch/remote not fully restored: after_local=$after_local before_local=$before_local remote_after=$remote_after remote_before=$remote_before"
        fi
    elif [[ $rc -eq 0 ]]; then
        if gofmt -e "$work/scripts/runtime_tmux_manifest_test.go" >/dev/null 2>&1; then
            record_pass "bounded/additive-both-invalid-go-never-certified (rc=0, resolution is valid Go)"
        else
            record_fail "bounded/additive-both-invalid-go-never-certified" \
                "rc=0 (certified success) but the resolved file is NOT valid Go — duplicate-declaration corruption reached the push step: $(tr '\n' '|' < "$work/scripts/runtime_tmux_manifest_test.go")"
        fi
    else
        record_fail "bounded/additive-both-invalid-go-never-certified" "expected rc=12 or rc=0-with-valid-Go, got rc=$rc, output: $output"
    fi
    rm -rf "$remote" "$work" "$seed"
}

# bounded_go_scenario <label> <expect: refused|resolved> <path> <base> <feature> <main>
#
# Builds a bare remote with <path> = <base> on main, a pushed `feature` branch
# that sets it to <feature>, and main advanced to <main>; clones, checks out
# feature and runs attempt_bounded_self_rebase feature main. "refused" demands
# rc=12 with local HEAD, the remote feature sha, the work tree and the markers
# all exactly as before (no push). "resolved" demands rc=0, the remote equal
# to local HEAD, no markers, and a result gofmt accepts.
bounded_go_scenario() {
    local label="$1" expect="$2" path="$3" base="$4" ours="$5" theirs="$6"
    local remote work seed
    remote="$(new_bare_remote)"
    seed="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-seed.XXXXXX")"
    git clone -q "$remote" "$seed" 2>/dev/null
    (
        cd "$seed" || exit 1
        git config commit.gpgsign false
        mkdir -p "$(dirname "$path")"
        printf '%s' "$base" > "$path"
        git add -A && git commit -qm base
        git push -q origin main
        git checkout -q -b feature
        printf '%s' "$ours" > "$path"
        git add -A && git commit -qm "feature change"
        git push -q origin feature
        git checkout -q main
        printf '%s' "$theirs" > "$path"
        git add -A && git commit -qm "main change"
        git push -q origin main
    )
    work="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-work.XXXXXX")"
    git clone -q "$remote" "$work"
    ( cd "$work" && git config commit.gpgsign false && git checkout -q feature )

    local before_local remote_before
    before_local="$(git -C "$work" rev-parse HEAD)"
    remote_before="$(remote_sha "$remote" refs/heads/feature)"

    local output rc push_log
    push_log="$(mktemp "${TMPDIR:-/tmp}/gc-deployer-rebase-push.XXXXXX")"
    output="$(
        cd "$work" || exit 1
        # The caller redirects push output. Record attempts independently,
        # even if a no-op push would leave the remote SHA unchanged.
        # shellcheck disable=SC2329
        git() {
            [[ "${1:-}" != push ]] || printf '%s\n' attempted >> "$push_log"
            command git "$@"
        }
        attempt_bounded_self_rebase feature main 2>&1
    )"; rc=$?

    local after_local remote_after
    after_local="$(git -C "$work" rev-parse HEAD)"
    remote_after="$(remote_sha "$remote" refs/heads/feature)"

    if [[ "$expect" == "refused" ]]; then
        if [[ $rc -eq 12 \
              && "$after_local" == "$before_local" \
              && "$remote_after" == "$remote_before" \
              && ! -s "$push_log" \
              && -z "$(git -C "$work" status --porcelain 2>/dev/null)" ]] \
           && ! has_markers "$work"; then
            record_pass "$label (rc=12, HEAD and remote unchanged, no markers)"
        else
            record_fail "$label" \
                "expected rc=12 untouched; rc=$rc before_local=$before_local after_local=$after_local remote_before=$remote_before remote_after=$remote_after output=$output content: $(tr '\n' '|' < "$work/$path")"
        fi
    else
        if [[ $rc -eq 0 \
              && "$remote_after" == "$after_local" ]] \
           && ! has_markers "$work" \
           && gofmt -e "$work/$path" >/dev/null 2>&1; then
            record_pass "$label (rc=0, union pushed, valid Go)"
        else
            record_fail "$label" \
                "expected rc=0 pushed valid Go; rc=$rc after_local=$after_local remote_after=$remote_after output=$output content: $(tr '\n' '|' < "$work/$path")"
        fi
    fi
    rm -rf "$remote" "$work" "$seed"
    rm -f "$push_log"
}

# Round-1 review of ga-nlvpzq (ga-x7rsyi9) probe P2: the SAME line is rewritten
# on both sides (base `want := 1`, feature `want := 2`, main `want := 3`). The
# conflict hunk is both-non-empty-and-differ in an allowlisted _test.go, the
# ours-then-theirs union parses, yet it redeclares `want` and `go vet` rejects
# it ("no new variables on left side of :="). The three-way base is non-empty,
# so this is a real conflict, never an additive-both union.
test_bounded_rebase_same_line_rewritten_both_sides_refused() {
    bounded_go_scenario "bounded/same-line-rewritten-both-sides-refused" refused \
        pkg/widget_test.go \
'package widget

import "testing"

func TestWidget(t *testing.T) {
	want := 1
	_ = want
}
' \
'package widget

import "testing"

func TestWidget(t *testing.T) {
	want := 2
	_ = want
}
' \
'package widget

import "testing"

func TestWidget(t *testing.T) {
	want := 3
	_ = want
}
'
}

# Probe P3: both sides append a top-level `func TestNew` with DIFFERENT bodies
# at the end of the file (one-line bodies, so git keeps the hunk to the
# differing line and the union is balanced rather than cut mid-block). The base
# side of the hunk is empty (two pure insertions), so a base-aware check
# cannot see it; the union parses but
# `go vet` reports "TestNew redeclared in this block". Must be refused.
test_bounded_rebase_same_named_top_level_func_both_sides_refused() {
    bounded_go_scenario "bounded/same-named-top-level-func-both-sides-refused" refused \
        pkg/widget_test.go \
'package widget

import "testing"

func TestExisting(t *testing.T) {}
' \
'package widget

import "testing"

func TestExisting(t *testing.T) {}

func TestNew(t *testing.T) { t.Log("feature body") }
' \
'package widget

import "testing"

func TestExisting(t *testing.T) {}

func TestNew(t *testing.T) { t.Log("main body") }
'
}

# Probe P4 (non-regression, passes before and after the fix): feature adds
# TestFeatureOnly and main adds TestMainOnly after a shared existing test. The
# legitimate additive union has distinct names and must still resolve (rc=0).
test_bounded_rebase_distinct_additive_go_tests_still_resolve() {
    bounded_go_scenario "bounded/distinct-additive-go-tests-still-resolve" resolved \
        pkg/widget_test.go \
'package widget

import "testing"

func TestExisting(t *testing.T) {}
' \
'package widget

import "testing"

func TestExisting(t *testing.T) {}

func TestFeatureOnly(t *testing.T) {}
' \
'package widget

import "testing"

func TestExisting(t *testing.T) {}

func TestMainOnly(t *testing.T) {}
'
}

# Round-2 review of ga-nlvpzq (ga-99czjsz4) blocking B. The bounded rebase runs
# git with merge.conflictStyle=diff3, which keeps a line BOTH sides added inside
# the conflict hunk instead of moving it out (the default style does), so the
# keep-both union writes every shared line twice. Each of I1-I3 is base plus one
# feature edit plus one main edit that share their leading line; the union would
# be pushed with that line repeated, so the classifier must refuse it (rc=12,
# HEAD and remote untouched), never certify it.
#
# I1: both sides add the same import. The union parses (gofmt accepts a repeated
# import) and the column-1 func/type/var/const scan cannot see it, so only the
# shared-line refusal stops it; go vet says "os redeclared in this block".
test_bounded_rebase_shared_import_both_sides_refused() {
    bounded_go_scenario "bounded/shared-import-both-sides-refused" refused \
        pkg/widget_test.go \
'package widget

import (
	"fmt"
	"testing"
)

func TestExisting(t *testing.T) { fmt.Println() }
' \
'package widget

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestExisting(t *testing.T) { fmt.Println() }
' \
'package widget

import (
	"fmt"
	"os"
	"testing"
)

func TestExisting(t *testing.T) { fmt.Println() }
'
}

# I2: both sides append the same `got := compute()` to one test body, then log
# it differently. The union would declare `got` twice (compile error: no new
# variables on left side of :=).
test_bounded_rebase_shared_local_declaration_both_sides_refused() {
    bounded_go_scenario "bounded/shared-local-declaration-both-sides-refused" refused \
        pkg/widget_test.go \
'package widget

import "testing"

func compute() int { return 1 }

func TestCompute(t *testing.T) {
	t.Log("start")
}
' \
'package widget

import "testing"

func compute() int { return 1 }

func TestCompute(t *testing.T) {
	t.Log("start")
	got := compute()
	t.Log(got)
}
' \
'package widget

import "testing"

func compute() int { return 1 }

func TestCompute(t *testing.T) {
	t.Log("start")
	got := compute()
	t.Log(got, "again")
}
'
}

# I3: a doc file (also allowlisted). Both sides add a note under a new
# `## Unreleased` heading; the union would hold two such headings.
test_bounded_rebase_shared_heading_both_sides_refused() {
    bounded_go_scenario "bounded/shared-heading-both-sides-refused" refused \
        CHANGELOG.md \
'# Changelog

## 1.0.0

- first release
' \
'# Changelog

## Unreleased

- feature note

## 1.0.0

- first release
' \
'# Changelog

## Unreleased

- main note

## 1.0.0

- first release
'
}

# Over-refusal guard for the shared-line rule: two added test functions that
# share only blank lines, a closing brace and a MIDDLE line (`t.Parallel()`)
# are still a legitimate additive union (rc=0, valid Go, pushed). The rule must
# not turn every pair of similar tests into a refusal.
test_bounded_rebase_shared_middle_line_still_resolves() {
    bounded_go_scenario "bounded/shared-middle-line-still-resolves" resolved \
        pkg/widget_test.go \
'package widget

import "testing"

func TestExisting(t *testing.T) {}
' \
'package widget

import "testing"

func TestExisting(t *testing.T) {}

func TestFeatureOnly(t *testing.T) {
	t.Parallel()
	t.Log("feature")
}
' \
'package widget

import "testing"

func TestExisting(t *testing.T) {}

func TestMainOnly(t *testing.T) {
	t.Parallel()
	t.Log("main")
}
'
}

# write_go_conflict <path> <ours_block> <theirs_block>: a Go file whose one
# conflict hunk has no diff3 base section (two pure insertions).
write_go_conflict() {
    local path="$1" ours="$2" theirs="$3"
    {
        printf 'package widget\n\n'
        echo "<<<<<<< HEAD"
        printf '%s\n' "$ours"
        echo "======="
        printf '%s\n' "$theirs"
        echo ">>>>>>> branch"
    } > "$path"
}

# Direct classifier cases for the top-level duplicate-declaration check on an
# allowed keep-both *.go union: a repeated func, type, var or const name, or a
# repeated method on the same receiver, is refused (rc=1, file untouched);
# the same method name on different receivers, any number of init funcs and
# blank-identifier declarations, and a declaration-looking line inside a raw
# string are not duplicates (rc=0).
test_resolve_go_duplicate_top_level_declaration() {
    local d; d="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-dup.XXXXXX")"
    local name ours theirs want rc before
    # name|ours|theirs|want
    local cases=(
        'dup-func|func TestNew() { a() }|func TestNew() { b() }|1'
        'dup-type|type Widget struct{ A int }|type Widget struct{ B int }|1'
        'dup-var|var cache = 1|var cache = 2|1'
        'dup-const|const limit = 1|const limit = 2|1'
        'dup-method-same-receiver|func (w *Widget) Run() { a() }|func (w *Widget) Run() { b() }|1'
        'dup-method-value-vs-pointer-receiver|func (w Widget) Run() { a() }|func (w *Widget) Run() { b() }|1'
        'dup-generic-method|func (w *Box[T]) Get() { a() }|func (w *Box[K]) Get() { b() }|1'
        'same-method-different-receivers|func (w *Widget) Run() { a() }|func (g *Gadget) Run() { b() }|0'
        'distinct-funcs|func TestA() { a() }|func TestB() { b() }|0'
        'repeated-init|func init() { a() }|func init() { b() }|0'
        'repeated-blank|var _ = a|var _ = b|0'
    )
    local c
    for c in "${cases[@]}"; do
        IFS='|' read -r name ours theirs want <<< "$c"
        write_go_conflict "$d/f.go" "$ours" "$theirs"
        before="$(cat "$d/f.go")"
        resolve_conflict_markers_in_file "$d/f.go" 1 >/dev/null 2>&1; rc=$?
        if [[ $rc -eq $want ]] \
           && { [[ $want -eq 0 ]] || [[ "$(cat "$d/f.go")" == "$before" ]]; }; then
            record_pass "resolve/go-duplicate-top-level/$name (rc=$want)"
        else
            record_fail "resolve/go-duplicate-top-level/$name" \
                "expected rc=$want, got rc=$rc, file: $(tr '\n' '|' < "$d/f.go")"
        fi
    done

    # A duplicate-looking line inside a raw string is not a declaration.
    cat > "$d/raw.go" <<'GOEOF'
package widget

@OURS HEAD
const doc = `
func TestNew() {}
` // doc
@SEP
const other = `
func TestNew() {}
` // other
@THEIRS branch
GOEOF
    materialize_markers "$d/raw.go"
    resolve_conflict_markers_in_file "$d/raw.go" 1 >/dev/null 2>&1; rc=$?
    if [[ $rc -eq 0 ]]; then
        record_pass "resolve/go-duplicate-top-level/raw-string-not-a-declaration (rc=0)"
    else
        record_fail "resolve/go-duplicate-top-level/raw-string-not-a-declaration" \
            "expected rc=0, got rc=$rc, file: $(tr '\n' '|' < "$d/raw.go")"
    fi
    rm -rf "$d"
}

# A diff3 base section is a three-way signal: a *.go hunk whose base side is
# non-empty and whose two sides both differ is a real conflict even when
# keep-both is allowed. (The bounded rebase turns diff3 on; this pins the
# classifier half directly.)
test_resolve_go_diff3_nonempty_base_is_real_conflict() {
    local d; d="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-diff3.XXXXXX")"
    cat > "$d/f.go" <<'GOEOF'
package widget

func f() {
@OURS HEAD
	want := 2
@BASE base
	want := 1
@SEP
	want := 3
@THEIRS branch
}
GOEOF
    materialize_markers "$d/f.go"
    local before rc
    before="$(cat "$d/f.go")"
    resolve_conflict_markers_in_file "$d/f.go" 1 >/dev/null 2>&1; rc=$?
    if [[ $rc -eq 1 && "$(cat "$d/f.go")" == "$before" ]]; then
        record_pass "resolve/go-diff3-nonempty-base-is-real-conflict (rc=1, file untouched)"
    else
        record_fail "resolve/go-diff3-nonempty-base-is-real-conflict" \
            "expected rc=1 untouched, got rc=$rc, file: $(tr '\n' '|' < "$d/f.go")"
    fi

    # Two pure insertions (empty base section) are still an additive union.
    cat > "$d/g.go" <<'GOEOF'
package widget

@OURS HEAD
func TestA() {}
@BASE base
@SEP
func TestB() {}
@THEIRS branch
GOEOF
    materialize_markers "$d/g.go"
    resolve_conflict_markers_in_file "$d/g.go" 1 >/dev/null 2>&1; rc=$?
    if [[ $rc -eq 0 ]] && grep -q TestA "$d/g.go" && grep -q TestB "$d/g.go"; then
        record_pass "resolve/go-diff3-empty-base-still-unions (rc=0)"
    else
        record_fail "resolve/go-diff3-empty-base-still-unions" \
            "expected rc=0 union, got rc=$rc, file: $(tr '\n' '|' < "$d/g.go")"
    fi
    rm -rf "$d"
}

# gofmt's diagnostic must reach the caller: an unparseable *.go union is
# refused (rc=1) AND its first diagnostic line is printed to stderr rather
# than discarded, so the deployer's log says why the file was refused.
test_resolve_go_unparseable_prints_gofmt_diagnostic() {
    local d; d="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-diag.XXXXXX")"
    write_go_conflict "$d/f.go" 'func a() {' 'func b() {'
    local errout rc
    errout="$(resolve_conflict_markers_in_file "$d/f.go" 1 2>&1 >/dev/null)"
    resolve_conflict_markers_in_file "$d/f.go" 1 >/dev/null 2>&1; rc=$?
    if [[ $rc -eq 1 && "$errout" == *"not valid Go"* && "$errout" == *"f.go"* ]]; then
        record_pass "resolve/go-unparseable-prints-gofmt-diagnostic (rc=1, stderr names the parse error)"
    else
        record_fail "resolve/go-unparseable-prints-gofmt-diagnostic" \
            "expected rc=1 and stderr containing 'not valid Go' and the path; rc=$rc stderr=[$errout]"
    fi
    rm -rf "$d"
}

# The gofmt diagnostic is echoed from file content, so it is untrusted: control
# bytes (an ESC from a terminal escape sequence in a string literal) are
# stripped and the line is capped, so a hostile or merely huge literal cannot
# repaint the deployer's terminal or flood its log (round-2 review, minor).
test_resolve_go_diagnostic_is_sanitised_and_capped() {
    local d; d="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-sanitise.XXXXXX")"
    local esc long
    esc="$(printf '\033')"
    long="$(printf '%0400d' 0)"
    write_go_conflict "$d/f.go" "\"a${esc}[31mb${long}\"" "\"c${esc}[0md${long}\""
    local errout rc
    errout="$(resolve_conflict_markers_in_file "$d/f.go" 1 2>&1 >/dev/null)"
    resolve_conflict_markers_in_file "$d/f.go" 1 >/dev/null 2>&1; rc=$?
    local diag="${errout#*not valid Go: }"
    if [[ $rc -eq 1 && "$errout" == *"not valid Go"* \
          && "$errout" != *"$esc"* && ${#diag} -le 300 ]]; then
        record_pass "resolve/go-diagnostic-sanitised-and-capped (rc=1, no control bytes, diagnostic <= 300 chars)"
    else
        record_fail "resolve/go-diagnostic-sanitised-and-capped" \
            "expected rc=1, no ESC byte and a diagnostic of at most 300 chars; rc=$rc len=${#diag} stderr=[$(printf '%s' "$errout" | cat -v | cut -c1-400)]"
    fi
    rm -rf "$d"
}

# A missing gofmt is its own error, not a parse failure: the *.go check cannot
# run, so the resolution is refused with rc=2 and a message that names gofmt.
# The PATH here holds only the tools the classifier needs, minus gofmt.
test_resolve_go_missing_gofmt_is_its_own_error() {
    local d bin t p; d="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-nogofmt.XXXXXX")"
    bin="$d/bin"; mkdir -p "$bin"
    for t in awk mktemp rm mv head cat tr dirname; do
        p="$(command -v "$t" 2>/dev/null)" && [[ -n "$p" && "$p" == /* ]] && ln -s "$p" "$bin/$t"
    done
    write_go_conflict "$d/f.go" 'func TestA() {}' 'func TestB() {}'
    local before errout rc
    before="$(cat "$d/f.go")"
    errout="$( ( PATH="$bin"; hash -r; resolve_conflict_markers_in_file "$d/f.go" 1 ) 2>&1 >/dev/null )"
    ( PATH="$bin"; hash -r; resolve_conflict_markers_in_file "$d/f.go" 1 ) >/dev/null 2>&1; rc=$?
    if [[ $rc -eq 2 && "$errout" == *"gofmt not found"* && "$(cat "$d/f.go")" == "$before" ]]; then
        record_pass "resolve/go-missing-gofmt-is-its-own-error (rc=2, 'gofmt not found', file untouched)"
    else
        record_fail "resolve/go-missing-gofmt-is-its-own-error" \
            "expected rc=2 with 'gofmt not found' and the file untouched; rc=$rc stderr=[$errout]"
    fi
    rm -rf "$d"
}

# Bead-required case 4 (dynamic half): confirm --force-with-lease (not
# --force) is what's actually invoked, by proving the lease's staleness
# protection is live — a concurrent push to the remote after our clone must
# cause our own push to be REJECTED (rc=13) and must NOT be clobbered. A bare
# --force would have silently destroyed the concurrent commit; this test
# would not catch that with a static grep alone, so it exercises the real
# git behavior end-to-end.
test_bounded_rebase_stale_lease_returns_13() {
    local remote work seed intruder
    remote="$(new_bare_remote)"
    seed="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-seed.XXXXXX")"
    git clone -q "$remote" "$seed" 2>/dev/null
    (
        cd "$seed" || exit 1
        git config commit.gpgsign false
        printf 'base\n' > f.txt; git add -A; git commit -qm base
        git push -q origin main
        git checkout -q -b feature
        printf 'feature file\n' > feature.txt; git add -A; git commit -qm "feature adds feature.txt"
        git push -q origin feature
        git checkout -q main
        printf 'main file\n' > main-only.txt; git add -A; git commit -qm "main adds main-only.txt"
        git push -q origin main
    )

    # Our worktree clones now — its refs/remotes/origin/feature snapshot is
    # taken here and will go stale the moment the intruder pushes below.
    work="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-work.XXXXXX")"
    git clone -q "$remote" "$work"
    ( cd "$work" && git config commit.gpgsign false && git checkout -q feature )

    # A concurrent actor advances `feature` on the remote after our clone.
    intruder="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-intruder.XXXXXX")"
    git clone -q "$remote" "$intruder"
    (
        cd "$intruder" || exit 1
        git config commit.gpgsign false
        git checkout -q feature
        printf 'intruder file\n' > intruder.txt; git add -A; git commit -qm "concurrent push to feature"
        git push -q origin feature
    )
    local remote_intruded; remote_intruded="$(remote_sha "$remote" refs/heads/feature)"

    local output rc
    output="$(cd "$work" && attempt_bounded_self_rebase feature main 2>&1)"; rc=$?

    local remote_final; remote_final="$(remote_sha "$remote" refs/heads/feature)"
    if [[ $rc -eq 13 && "$remote_final" == "$remote_intruded" ]]; then
        record_pass "bounded/stale-lease-returns-13 (rejected push, intruder commit preserved)"
    else
        record_fail "bounded/stale-lease-returns-13" \
            "rc=$rc remote_intruded=$remote_intruded remote_final=$remote_final output=$output"
    fi
    rm -rf "$remote" "$work" "$seed" "$intruder"
}

# Reproduces the real-world false-rejection this fix addresses: <branch> is
# not covered by the remote's configured fetch refspec (only base_ref is,
# matching deployer worktrees whose remote.origin.fetch is restricted to
# main/validator refs). The tracking ref for <branch> exists locally (via a
# one-off fetch, as the real workflow performs) and is verified fresh, but
# bare --force-with-lease still rejects it as stale because it resolves its
# expected value through the refspec mapping rather than the ref itself.
test_bounded_rebase_restricted_fetch_refspec_still_pushes() {
    local remote work seed
    remote="$(new_bare_remote)"
    seed="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-seed.XXXXXX")"
    git clone -q "$remote" "$seed" 2>/dev/null
    (
        cd "$seed" || exit 1
        git config commit.gpgsign false
        printf 'base\n' > f.txt; git add -A; git commit -qm base
        git push -q origin main
        git checkout -q -b feature
        printf 'feature file\n' > feature.txt; git add -A; git commit -qm "feature adds feature.txt"
        git push -q origin feature
        git checkout -q main
        printf 'main file\n' > main-only.txt; git add -A; git commit -qm "main adds main-only.txt"
        git push -q origin main
    )

    work="$(mktemp -d "${TMPDIR:-/tmp}/gc-deployer-rebase-work.XXXXXX")"
    git clone -q "$remote" "$work"
    (
        cd "$work" || exit 1
        git config commit.gpgsign false
        # Restrict to main-only, like the real deployer worktrees this bug
        # was found in — `feature` is deliberately NOT a configured refspec.
        git config --unset-all remote.origin.fetch
        git config --add remote.origin.fetch '+refs/heads/main:refs/remotes/origin/main'
        # One-off fetch of the branch itself, as the real workflow does,
        # populating the tracking ref outside the configured refspec.
        git fetch -q origin refs/heads/feature:refs/remotes/origin/feature
        git checkout -q -B feature refs/remotes/origin/feature
    )

    local before_local output rc
    before_local="$(git -C "$work" rev-parse HEAD)"
    output="$(cd "$work" && attempt_bounded_self_rebase feature main 2>&1)"; rc=$?
    if [[ $rc -ne 0 ]]; then
        record_fail "bounded/restricted-fetch-refspec-still-pushes" "expected rc=0, got rc=$rc, output: $output"
        rm -rf "$remote" "$work" "$seed"; return
    fi
    local after_sha remote_after
    after_sha="$(printf '%s\n' "$output" | sed -n 's/^AFTER_SHA=//p')"
    remote_after="$(remote_sha "$remote" refs/heads/feature)"
    if [[ "$before_local" != "" && -n "$after_sha" && "$remote_after" == "$after_sha" ]]; then
        record_pass "bounded/restricted-fetch-refspec-still-pushes (rc=0, pushed despite refspec restriction)"
    else
        record_fail "bounded/restricted-fetch-refspec-still-pushes" \
            "before_local=$before_local after_sha=$after_sha remote_after=$remote_after"
    fi
    rm -rf "$remote" "$work" "$seed"
}

# A nonempty diff3 base distinguishes deleting a statement from adding one.
# Exercise both side orientations and both direct keep-both policies against
# real unmerged index entries, rather than manufacturing a two-way marker.
test_git_diff3_delete_edit_refused() {
    local base deleted edited direction policy ours theirs d before rc label path
    for path in pkg/f_test.go docs/guide.md; do
      if [[ "$path" == *.go ]]; then
        base=$'package widget\n\nfunc f() {\n\tprintln("base")\n}\n'
        deleted=$'package widget\n\nfunc f() {\n}\n'
        edited=$'package widget\n\nfunc f() {\n\tprintln("edited")\n}\n'
      else
        base=$'# Guide\n\nbase paragraph\n\nend\n'
        deleted=$'# Guide\n\nend\n'
        edited=$'# Guide\n\nedited paragraph\n\nend\n'
      fi
      for direction in main-delete branch-delete; do
        if [[ "$direction" == main-delete ]]; then
            ours="$edited"; theirs="$deleted"
        else
            ours="$deleted"; theirs="$edited"
        fi
        for policy in 0 1; do
            label="git/diff3-$direction-edit-refused/$path/keepboth-$policy"
            d="$(make_conflict_repo "$path" "$base" "$ours" "$theirs" diff3)"
            before="$(cat "$d/$path")"
            if ! in_conflict "$d" || ! grep -q '^|||||||' "$d/$path"; then
                record_fail "$label" "fixture did not produce a real diff3 conflict"
            else
                resolve_conflict_markers_in_file "$d/$path" "$policy" >/dev/null 2>&1; rc=$?
                if [[ $rc -eq 1 && "$(cat "$d/$path")" == "$before" ]] && in_conflict "$d"; then
                    record_pass "$label (rc=1, conflict and index untouched)"
                else
                    record_fail "$label" "expected rc=1 with the conflict untouched; rc=$rc content=$(tr '\n' '|' < "$d/$path")"
                fi
            fi
            git -C "$d" rebase --abort >/dev/null 2>&1 || true
            rm -rf "$d"
        done
        bounded_go_scenario "bounded/diff3-$direction-edit-refused/$path" refused \
            "$path" "$base" "$ours" "$theirs"
      done
    done
}

test_resolve_diff3_identical_sides_still_resolve() {
    local d policy rc label
    d="$(new_repo)"
    for policy in 0 1; do
        cat > "$d/f.go" <<'GOEOF'
package widget

func f() {
@OURS HEAD
    println("same")
@BASE base
    println("old")
@SEP
    println("same")
@THEIRS branch
}
GOEOF
        materialize_markers "$d/f.go"
        resolve_conflict_markers_in_file "$d/f.go" "$policy" >/dev/null 2>&1; rc=$?
        label="resolve/diff3-identical-nonempty-base/keepboth-$policy"
        if [[ $rc -eq 0 && "$(grep -c 'println("same")' "$d/f.go")" == 1 ]] && ! grep -q 'println("old")' "$d/f.go"; then
            record_pass "$label (rc=0, identical side emitted once)"
        else
            record_fail "$label" "expected one identical side; rc=$rc content=$(tr '\n' '|' < "$d/f.go")"
        fi
    done
    rm -rf "$d"
}

# A union can parse while putting featureA() in B. Refusal must preserve the
# actual conflict and its index, in either side orientation. The balanced
# same-block control below still resolves and keeps both A statements in A.
test_git_sibling_subtest_union_refused() {
    local base adds_a opens_b direction ours theirs d before rc label
    base=$'package widget\n\nimport "testing"\n\nfunc TestF(t *testing.T) {\n\tt.Run("A", func(t *testing.T) {\n\t\tline1()\n\t})\n}\n'
    adds_a=$'package widget\n\nimport "testing"\n\nfunc TestF(t *testing.T) {\n\tt.Run("A", func(t *testing.T) {\n\t\tline1()\n\t\tfeatureA()\n\t})\n}\n'
    opens_b=$'package widget\n\nimport "testing"\n\nfunc TestF(t *testing.T) {\n\tt.Run("A", func(t *testing.T) {\n\t\tline1()\n\t\tmainA()\n\t})\n\tt.Run("B", func(t *testing.T) {\n\t\tmainB()\n\t})\n}\n'
    for direction in main-opens-B branch-opens-B; do
        if [[ "$direction" == main-opens-B ]]; then
            ours="$adds_a"; theirs="$opens_b"
        else
            ours="$opens_b"; theirs="$adds_a"
        fi
        label="git/sibling-subtest-$direction-refused"
        d="$(make_conflict_repo f_test.go "$base" "$ours" "$theirs" diff3)"
        before="$(cat "$d/f_test.go")"
        if ! in_conflict "$d"; then
            record_fail "$label" "fixture did not produce a real conflict"
        else
            resolve_conflict_markers_in_file "$d/f_test.go" 1 >/dev/null 2>&1; rc=$?
            if [[ $rc -eq 1 && "$(cat "$d/f_test.go")" == "$before" ]] && in_conflict "$d"; then
                record_pass "$label (rc=1, conflict and index untouched)"
            else
                local parse=invalid owner=A
                gofmt -e "$d/f_test.go" >/dev/null 2>&1 && parse=valid
                if awk '/t.Run\("B"/ { in_b=1 } in_b && /featureA\(\)/ { found=1 } END { exit !found }' "$d/f_test.go"; then owner=B; fi
                record_fail "$label" "expected refusal without changing the conflict; rc=$rc Go=$parse featureA-owner=$owner content=$(tr '\n' '|' < "$d/f_test.go")"
            fi
        fi
        git -C "$d" rebase --abort >/dev/null 2>&1 || true
        rm -rf "$d"
        bounded_go_scenario "bounded/sibling-subtest-$direction-refused" refused \
            pkg/f_test.go "$base" "$ours" "$theirs"
    done

    # Both branches add within A, and B already exists outside the hunk.
    base="$opens_b"
    # Both insert after the same existing statement, forcing a conflict
    # whose two sides are balanced additions inside A.
    ours="${base/mainA()/$'mainA()\n\t\tfeatureA()'}"
    theirs="${base/mainA()/$'mainA()\n\t\totherA()'}"
    bounded_go_scenario "bounded/balanced-same-subtest-additions-resolve" resolved \
        pkg/f_test.go "$base" "$ours" "$theirs"
}

# Braces in literals and comments are text, not structure. A side that leaves a
# block open is still unbalanced when such a brace makes the two counts agree,
# and a side that opens a comment would swallow the other side's lines.
test_git_brace_in_literal_or_comment_union_refused() {
    local head tail base adds one name direction ours theirs d before rc label
    head=$'package widget\n\nimport "testing"\n\nfunc TestF(t *testing.T) {\n\tt.Run("A", func(t *testing.T) {\n\t\tout := render()\n'
    tail=$'\t})\n}\n'
    adds=$'\t\tmustA(t, out)\n'
    for name in string rune line-comment block-comment raw-multiline comment-opened; do
        base="$head$tail"
        case "$name" in
        string)
            one=$'\t\tmustStartWith(t, out, "{")\n\t})\n\tt.Run("B", func(t *testing.T) {\n\t\tmustEndWith(t, out, "}")\n' ;;
        rune)
            one=$'\t\tmustStartWith(t, out, \'{\')\n\t})\n\tt.Run("B", func(t *testing.T) {\n\t\tmustEndWith(t, out, \'}\')\n' ;;
        line-comment)
            one=$'\t\tmainA() // opens {\n\t})\n\tt.Run("B", func(t *testing.T) {\n\t\tmainB() // closes }\n' ;;
        block-comment)
            one=$'\t\tmainA() /* {\n\t\t{ */\n\t})\n\tt.Run("B", func(t *testing.T) {\n\t\tmainB() /* }\n\t\t} */\n' ;;
        raw-multiline)
            one=$'\t\tmustStartWith(t, out, `\n{\n`)\n\t})\n\tt.Run("B", func(t *testing.T) {\n\t\tmustEndWith(t, out, `\n}\n`)\n' ;;
        comment-opened)
            # The context line "// old */" would close the comment main opens,
            # so a union parses with the branch line commented out.
            base="$head"$'\t\t// old */\n'"$tail"
            one=$'\t\tmainA()\n\t\t/*\n' ;;
        esac
        for direction in main-first branch-first; do
            if [[ "$direction" == main-first ]]; then
                ours="${base/render()$'\n'/render()$'\n'$adds}"
                theirs="${base/render()$'\n'/render()$'\n'$one}"
            else
                ours="${base/render()$'\n'/render()$'\n'$one}"
                theirs="${base/render()$'\n'/render()$'\n'$adds}"
            fi
            label="git/brace-in-$name-$direction-refused"
            d="$(make_conflict_repo f_test.go "$base" "$ours" "$theirs" diff3)"
            before="$(cat "$d/f_test.go")"
            if ! in_conflict "$d"; then
                record_fail "$label" "fixture did not produce a real conflict"
            else
                resolve_conflict_markers_in_file "$d/f_test.go" 1 >/dev/null 2>&1; rc=$?
                if [[ $rc -eq 1 && "$(cat "$d/f_test.go")" == "$before" ]] && in_conflict "$d"; then
                    record_pass "$label (rc=1, conflict and index untouched)"
                else
                    record_fail "$label" "expected refusal without changing the conflict; rc=$rc content=$(tr '\n' '|' < "$d/f_test.go")"
                fi
            fi
            git -C "$d" rebase --abort >/dev/null 2>&1 || true
            rm -rf "$d"
            bounded_go_scenario "bounded/brace-in-$name-$direction-refused" refused \
                pkg/f_test.go "$base" "$ours" "$theirs"
        done
    done

    # A hunk can start inside a raw literal opened above it. Read from there,
    # the side below closes blocks it did not open.
    base=$'package widget\n\nfunc f() {\n\tif true {\n\t\twant := `\nrow\n`\n\t}\n}\n'
    ours="${base/$'row\n'/$'row\n{\n`\n\t}\n\tif false {\n\t\tother := `\n}\n'}"
    theirs="${base/$'row\n'/$'row\nextra\n'}"
    label="git/brace-in-raw-context-refused"
    d="$(make_conflict_repo f.go "$base" "$ours" "$theirs" diff3)"
    before="$(cat "$d/f.go")"
    if ! in_conflict "$d"; then
        record_fail "$label" "fixture did not produce a real conflict"
    else
        resolve_conflict_markers_in_file "$d/f.go" 1 >/dev/null 2>&1; rc=$?
        if [[ $rc -eq 1 && "$(cat "$d/f.go")" == "$before" ]] && in_conflict "$d"; then
            record_pass "$label (rc=1, conflict and index untouched)"
        else
            record_fail "$label" "expected refusal without changing the conflict; rc=$rc content=$(tr '\n' '|' < "$d/f.go")"
        fi
    fi
    git -C "$d" rebase --abort >/dev/null 2>&1 || true
    rm -rf "$d"

    # Control: balanced same-block additions still resolve when their literals
    # hold braces, quotes and comment openers.
    base="$head$tail"
    ours="${base/render()$'\n'/render()$'\n'$'\t\tmainA(t, out, "{}", \'"\', "/*", "a\\"b{}") // {}\n'}"
    theirs="${base/render()$'\n'/render()$'\n'$'\t\totherA(t, out, `//{}`) /* {} */\n'}"
    bounded_go_scenario "bounded/balanced-literal-brace-additions-resolve" resolved \
        pkg/f_test.go "$base" "$ours" "$theirs"
}

# ---------------------------------------------------------------------------
# Runner
# ---------------------------------------------------------------------------

run_all() {
    test_additive_path_classification
    test_resolve_identical_takes_one
    test_resolve_one_side_empty_takes_nonempty
    test_resolve_both_add_refused_when_not_allowed
    test_resolve_both_add_kept_when_allowed
    test_resolve_malformed_markers_refused
    test_git_disjoint_keepboth_source
    test_git_one_side_empty_resolves
    test_git_both_add_tests_keepboth
    test_git_identical_take_one
    test_git_real_conflict_refused
    test_git_delete_modify_refused
    test_push_never_bare_force
    test_bounded_rebase_uses_force_with_lease
    test_bounded_rebase_protected_branch_refused
    test_bounded_rebase_wrong_branch_refused
    test_bounded_rebase_dirty_tree_refused
    test_bounded_rebase_noop_when_already_ancestor
    test_bounded_rebase_clean_fastforward_succeeds
    test_bounded_rebase_trivial_conflict_resolves_and_succeeds
    test_bounded_rebase_real_conflict_refused_untouched
    test_bounded_rebase_additive_both_invalid_go_never_certified
    test_bounded_rebase_same_line_rewritten_both_sides_refused
    test_bounded_rebase_same_named_top_level_func_both_sides_refused
    test_bounded_rebase_distinct_additive_go_tests_still_resolve
    test_bounded_rebase_shared_import_both_sides_refused
    test_bounded_rebase_shared_local_declaration_both_sides_refused
    test_bounded_rebase_shared_heading_both_sides_refused
    test_bounded_rebase_shared_middle_line_still_resolves
    test_resolve_go_duplicate_top_level_declaration
    test_resolve_go_diff3_nonempty_base_is_real_conflict
    test_resolve_go_unparseable_prints_gofmt_diagnostic
    test_resolve_go_diagnostic_is_sanitised_and_capped
    test_resolve_go_missing_gofmt_is_its_own_error
    test_bounded_rebase_stale_lease_returns_13
    test_bounded_rebase_restricted_fetch_refspec_still_pushes
    test_git_diff3_delete_edit_refused
    test_resolve_diff3_identical_sides_still_resolve
    test_git_sibling_subtest_union_refused
    test_git_brace_in_literal_or_comment_union_refused

    echo
    echo "pass=$pass fail=$fail"
    [[ $fail -eq 0 ]]
}

run_all
