#!/usr/bin/env bash
#
# rebase-resolve-lib.sh — conservative trivial-conflict auto-resolution for
# the deployer's bounded self-rebase path (bead ga-gcy0cd; architecture
# ga-h7hnpt FR-5/FR-6).
#
# is_additive_keepboth_path, resolve_conflict_markers_in_file, and
# attempt_trivial_conflict_resolution below are a PORTED COPY of
# packs/maintainer-pr-review/scripts/rebase-resolve-lib.sh (byte-identical
# logic) — copied rather than shared, matching this codebase's established
# per-pack script-copy convention (e.g. worktree-setup.sh is independently
# copied into 15+ packs). There is no shared cross-pack lib directory; do NOT
# modify the maintainer-pr-review original to stay in sync with this file or
# vice versa, and do not import across packs. If the two copies drift and
# need a bugfix in lockstep repeatedly, that's a signal to revisit the
# no-shared-lib decision (see ga-h7hnpt Trade-offs) — not to improvise an
# import here.
#
# This file ONLY defines functions; sourcing it must not produce output or
# mutate state. It is sourced by the deployer's evaluate-gate step
# (formulas/mol-deployer-gate.formula.toml, prompts/deployer.md Guardrails)
# and by tests/test-rebase-resolve.sh.
#
# DESIGN — err toward routing, never toward a wrong auto-resolve.
#
# A wrong auto-resolve silently corrupts the branch, so the bar for
# "trivial" is deliberately high. We resolve a conflicted file ONLY when EVERY
# conflict hunk in it falls into one of three provably-safe shapes:
#
#   1. IDENTICAL  — both sides of the hunk are byte-identical. Take one side.
#                   (Common when the same change was cherry-picked onto both
#                    branches.)
#
#   2. ONE-SIDE-EMPTY — one side of the hunk is empty and the other adds lines.
#                   This is a pure addition on one branch against no change on
#                   the other. Take the non-empty side. (Two branches
#                   appending to different regions of the same file
#                   frequently surface as one-side-empty hunks after rebase.)
#                   A non-empty diff3 base section means the empty side DELETED
#                   those lines and the other edited them: a REAL conflict on
#                   every path (ga-2943ryqt).
#
#   3. ADDITIVE-BOTH on an ALLOWLISTED additive file — both sides are non-empty
#                   and differ, AND the file path is a test / doc / fixture
#                   file (the only place "just keep both" is provably safe per
#                   the operator: "it's common that a and b both add tests and
#                   we just want both"). We KEEP BOTH sides (ours then theirs),
#                   dropping only the conflict markers. We do NOT do this for
#                   source code — concatenating two divergent code edits can
#                   produce a duplicate-definition or logic corruption. Test
#                   files ARE source, so every awk-resolved *.go path (any
#                   policy, not only a keep-both union) is additionally
#                   checked, in this order, before it is accepted
#                   (ga-nlvpzq, ga-x7rsyi9):
#                     a. a hunk whose diff3 base section is non-empty, with
#                        both sides differing, is a REAL conflict: both
#                        sides rewrote the same lines, which is not an
#                        addition (the bounded rebase turns diff3 on so the
#                        base section is present);
#                     b. the resolved file must parse (`gofmt -e`); the first
#                        diagnostic line is printed to stderr, and a missing
#                        gofmt is its own error (rc=2), not a parse failure;
#                     c. the resolved file must not declare the same
#                        column-1 top-level func, type, var or const name
#                        twice, nor the same method (receiver type plus name)
#                        twice. `init` and `_` are exempt, and lines inside a
#                        backtick raw string are ignored.
#                     d. a keep-both hunk whose two sides share a leading or
#                        trailing line (the diff3 hunk keeps lines both sides
#                        added) is a REAL conflict when that shared line is
#                        more than blank or brace-only punctuation, since the
#                        union would repeat it: a duplicate `"os"` import, a
#                        second `got := compute()`, a second `## Unreleased`
#                        heading (ga-99czjsz4). This applies to every
#                        keep-both path, docs included, not only *.go. Lines
#                        shared mid-hunk (`t.Parallel()` in two new tests)
#                        are not caught and do not refuse.
#                     e. a keep-both *.go hunk is a REAL conflict when either
#                        side closes a brace it did not open or leaves one open:
#                        the union could move the other side's lines into a
#                        sibling block, such as the next t.Run, and still parse
#                        (ga-0f2sij4s). Braces are counted twice, as written
#                        and over code alone (string, rune and raw literals and
#                        comments skipped, starting from the literal or comment
#                        the hunk opens in), and either count refuses. So a
#                        brace in a literal cannot balance a block a side
#                        leaves open. A side that opens or closes a raw literal
#                        or block comment for the lines after it is refused too.
#                   This is a SYNTACTIC check, not a type-check. Not covered:
#                   two pure insertions at the same point inside one block
#                   that redeclare a local with `:=`, and members of grouped
#                   `var (...)` / `const (...)` / `type (...)` blocks, a
#                   second name in `var a, b`, and a backtick in a comment or
#                   a double-quoted string. Those still need `go vet` (the
#                   pre-push hook's `bazel test //...`).
#
# If a file contains ANY hunk that is none of the above (i.e. both sides are
# non-empty, differ, and the file is NOT an allowlisted additive file), the
# whole file is declared a REAL conflict and resolution fails — the caller
# aborts the rebase and routes to the builder.
#
# Required external commands: git, awk, cmp, mktemp, tr, and gofmt (only for
# *.go resolutions; when it is missing those resolutions fail with rc=2).

# shellcheck source=./push-ownership-guard.sh disable=SC1091
. "$(dirname "${BASH_SOURCE[0]}")/push-ownership-guard.sh"

# is_additive_keepboth_path <path>
#
# Returns 0 when <path> is a test / doc / fixture file for which concatenating
# both sides of an additive conflict ("keep both") is safe. Conservative: an
# unrecognized path returns 1 so the only auto-keep-both behavior is on files
# whose semantics are "a bag of independent entries" (tests, docs, fixtures,
# changelog/news fragments), never on importable source.
is_additive_keepboth_path() {
    local path="$1"
    # Normalize to lowercase for matching; keep original for extension checks.
    local lower
    lower="$(printf '%s' "$path" | LC_ALL=C tr '[:upper:]' '[:lower:]')"
    local base="${path##*/}"
    local lbase
    lbase="$(printf '%s' "$base" | LC_ALL=C tr '[:upper:]' '[:lower:]')"

    # --- documentation ---
    case "$lbase" in
        *.md|*.mdx|*.rst|*.txt|*.adoc) return 0 ;;
    esac
    case "$lower" in
        docs/*|*/docs/*|doc/*|*/doc/*) return 0 ;;
        changelog*|*/changelog*|news/*|*/news/*|changes/*|*/changes/*) return 0 ;;
    esac

    # --- fixtures / golden / testdata ---
    case "$lower" in
        */fixtures/*|fixtures/*) return 0 ;;
        */testdata/*|testdata/*) return 0 ;;
        */__fixtures__/*) return 0 ;;
        */golden/*|golden/*|*.golden) return 0 ;;
        */snapshots/*|__snapshots__/*|*.snap) return 0 ;;
    esac

    # --- test source files (path- or name-based) ---
    case "$lower" in
        */tests/*|tests/*|*/test/*|test/*|*/__tests__/*) return 0 ;;
        spec/*|*/spec/*) return 0 ;;
    esac
    case "$lbase" in
        *_test.go|*_test.py|test_*.py|*.test.js|*.test.ts|*.test.jsx|*.test.tsx) return 0 ;;
        *.spec.js|*.spec.ts|*.spec.jsx|*.spec.tsx) return 0 ;;
        *_spec.rb|*_test.rb) return 0 ;;
        *.bats) return 0 ;;
        test-*.sh|test_*.sh|*-test.sh|*_test.sh) return 0 ;;
    esac

    return 1
}

# go_duplicate_top_level_declaration <file>
#
# Prints "<key> (lines A and B)" for the first top-level declaration in the Go
# file that repeats an earlier one, and nothing when there is none. Returns
# non-zero only when awk itself fails. Only column-1 declarations are
# considered: `func`, `type`, `var` and `const` share the package namespace and
# are keyed by identifier; a method is keyed by receiver base type plus name
# (pointer and generic parameters stripped). `init` and `_` may repeat. Lines
# inside a backtick raw string are skipped. Syntactic only; the ceiling is
# listed in the header's DESIGN item 3.
go_duplicate_top_level_declaration() {
    awk '
        function ident(s) {
            if (match(s, /^[A-Za-z0-9_]+/)) return substr(s, 1, RLENGTH)
            return ""
        }
        function ticks(s,   t) { t = s; return gsub(/`/, "", t) }
        {
            line = $0
            if (in_raw) {
                if (ticks(line) % 2 == 1) in_raw = 0
                next
            }
            key = ""
            if (line ~ /^func[ \t]*\(/) {
                rest = line
                sub(/^func[ \t]*\(/, "", rest)
                close_at = index(rest, ")")
                if (close_at > 0) {
                    recv = substr(rest, 1, close_at - 1)
                    after = substr(rest, close_at + 1)
                    gsub(/\[[^]]*\]/, "", recv)
                    n = split(recv, parts, /[ \t]+/)
                    rtype = parts[n]
                    sub(/^\*/, "", rtype)
                    sub(/^[ \t]+/, "", after)
                    name = ident(after)
                    if (name != "" && name != "_" && rtype != "") key = "method " rtype "." name
                }
            } else if (line ~ /^func[ \t]+[A-Za-z_]/) {
                rest = line
                sub(/^func[ \t]+/, "", rest)
                name = ident(rest)
                if (name != "init" && name != "_") key = "identifier " name
            } else if (line ~ /^(type|var|const)[ \t]+[A-Za-z_]/) {
                rest = line
                sub(/^(type|var|const)[ \t]+/, "", rest)
                name = ident(rest)
                if (name != "_") key = "identifier " name
            }
            if (key != "") {
                if (key in seen) {
                    print key " (lines " seen[key] " and " NR ")"
                    exit 0
                }
                seen[key] = NR
            }
            if (line !~ /^[ \t]*\/\// && ticks(line) % 2 == 1) in_raw = 1
        }
    ' "$1"
}

# resolve_conflict_markers_in_file <path> <allow_additive_keepboth: 0|1>
#
# Reads a single working-tree file containing git conflict markers and writes
# the resolved content back IN PLACE, but ONLY if every hunk is trivially
# resolvable per the rules above. Returns:
#   0  — file fully resolved (no markers left); file rewritten in place.
#   1  — file contains a real (non-trivial) conflict; file left UNTOUCHED.
#   2  — usage / IO error (treated as non-trivial by callers).
#
# <allow_additive_keepboth> is passed by the caller after it has checked
# is_additive_keepboth_path on the file. Keeping the path check in the caller
# (and passing a bare flag) makes this function easy to unit-test with either
# policy independent of path heuristics.
#
# Implementation note: we do the parse/classify/rewrite in a single awk pass so
# the logic is auditable in one place. awk exits 0 (resolved) / 1 (real
# conflict) / 2 (malformed markers); we mirror that exit code (awk's 3, an
# unbalanced-brace keep-both side, becomes 1 after the parse checks). awk only judges
# markers, not syntax, so for EVERY awk-resolved *.go path (whatever the
# keep-both policy) we then run the checks listed in the header's DESIGN item 3:
# an unparseable result or a repeated top-level declaration is downgraded from
# 0 to 1, and a missing gofmt returns 2 (ga-nlvpzq, ga-x7rsyi9). A diff3 base
# section is counted, not discarded: for *.go a non-empty base on a both-sides-
# differ hunk is a real conflict even when keep-both is allowed.
resolve_conflict_markers_in_file() {
    local path="$1"
    local allow_keepboth="${2:-0}"
    [[ -f "$path" ]] || return 2

    local is_go=0
    case "$path" in
        *.go) is_go=1 ;;
    esac

    local tmp
    tmp="$(mktemp "${TMPDIR:-/tmp}/gc-rebase-resolve.XXXXXX")" || return 2

    # awk state machine over conflict markers.
    #
    #   state 0: outside a conflict — copy lines through.
    #   state 1: inside "ours"  (after `<<<<<<<`, before `=======`).
    #   state 2: inside "theirs" (after `=======`, before `>>>>>>>`).
    #
    # A diff3-style merge can also emit a `|||||||` "base" section between ours
    # and `=======`. The base lines are never part of a resolution, but they are
    # counted (b_count): with one side empty, a non-empty base means that side
    # deleted what the other edited; for a *.go file a both-non-empty-and-differ
    # hunk with a non-empty base means both sides rewrote the same lines. Both
    # are real conflicts, not additions.
    #
    # For each completed hunk we decide:
    #   identical(ours,theirs)            -> emit ours
    #   one side empty, non-empty base    -> REAL CONFLICT (exit 1)
    #   ours empty, theirs non-empty      -> emit theirs
    #   theirs empty, ours non-empty      -> emit ours
    #   both empty                        -> emit nothing (degenerate; trivial)
    #   both non-empty & differ:
    #       *.go with a non-empty base    -> REAL CONFLICT (exit 1)
    #       allow_keepboth==1, *.go, a side with unbalanced braces
    #                                     -> REAL CONFLICT (exit 1)
    #       allow_keepboth==1, a shared non-trivial leading/trailing line
    #                                     -> REAL CONFLICT (exit 1)
    #       allow_keepboth==1             -> emit ours then theirs (union)
    #       else                          -> REAL CONFLICT (exit 1)
    local awk_rc=0
    awk -v allow_keepboth="$allow_keepboth" -v is_go="$is_go" '
        # 1 when the side closes a brace it did not open, or leaves one open.
        function unbalanced_braces(a, n,   i, j, c, d) {
            d = 0
            for (i = 1; i <= n; i++) {
                for (j = 1; j <= length(a[i]); j++) {
                    c = substr(a[i], j, 1)
                    if (c == "{") d++
                    else if (c == "}" && --d < 0) return 1
                }
            }
            return (d != 0)
        }
        # Brace depth after one Go line, counting code only. lex_mode carries an
        # open raw literal or block comment to the next line; lex_low records a
        # closing brace with nothing open.
        function go_code_depth(s, d,   i, c, q, len) {
            len = length(s)
            for (i = 1; i <= len; i++) {
                c = substr(s, i, 1)
                if (lex_mode == "`") {
                    if (c == "`") lex_mode = ""
                } else if (lex_mode == "*") {
                    if (c == "*" && substr(s, i + 1, 1) == "/") { lex_mode = ""; i++ }
                } else if (q != "") {
                    if (c == "\\") i++
                    else if (c == q) q = ""
                } else if (c == "\"" || c == "\047") {
                    q = c
                } else if (c == "`") {
                    lex_mode = c
                } else if (c == "/" && substr(s, i + 1, 1) == "/") {
                    break
                } else if (c == "/" && substr(s, i + 1, 1) == "*") {
                    lex_mode = "*"; i++
                } else if (c == "{") {
                    d++
                } else if (c == "}" && --d < 0) {
                    lex_low = 1
                }
            }
            return d
        }
        # 1 when the code of a side, read from where the hunk starts, closes a
        # block it did not open, leaves one open, or ends inside a different
        # literal or comment.
        function unbalanced_code(a, n,   i, d) {
            lex_mode = hunk_mode; lex_low = 0; d = 0
            for (i = 1; i <= n; i++) d = go_code_depth(a[i], d)
            return (lex_low || d != 0 || lex_mode != hunk_mode)
        }
        function flush_hunk(   i, n, ours_n, theirs_n, identical) {
            ours_n = o_count
            theirs_n = t_count
            identical = 0
            if (ours_n == theirs_n) {
                identical = 1
                for (i = 1; i <= ours_n; i++) {
                    if (ours[i] != theirs[i]) { identical = 0; break }
                }
            }
            if (identical) {
                for (i = 1; i <= ours_n; i++) print ours[i]
            } else if ((ours_n == 0 || theirs_n == 0) && b_count > 0) {
                # delete versus edit: taking the edit would undo the deletion.
                real_conflict = 1
                exit 1
            } else if (ours_n == 0) {
                for (i = 1; i <= theirs_n; i++) print theirs[i]
            } else if (theirs_n == 0) {
                for (i = 1; i <= ours_n; i++) print ours[i]
            } else {
                # both sides non-empty and differ.
                if (is_go == 1 && b_count > 0) {
                    real_conflict = 1
                    exit 1
                } else if (allow_keepboth == 1) {
                    # Refused after the parse checks, so an unparseable union
                    # still reports the gofmt diagnostic.
                    if (is_go == 1 && (unbalanced_braces(ours, ours_n) || unbalanced_braces(theirs, theirs_n) ||
                                       unbalanced_code(ours, ours_n) || unbalanced_code(theirs, theirs_n))) {
                        cross_block = 1
                    }
                    # diff3 keeps a line both sides added INSIDE the hunk, so
                    # the union would write it twice. A shared leading or
                    # trailing line that is more than blank or brace-only
                    # punctuation is therefore refused, never unioned.
                    n = (ours_n < theirs_n) ? ours_n : theirs_n
                    for (i = 1; i <= n; i++) {
                        if (ours[i] != theirs[i]) break
                        if (ours[i] !~ /^[ \t{}()\[\],;]*$/) { real_conflict = 1; exit 1 }
                    }
                    for (i = 0; i < n; i++) {
                        if (ours[ours_n - i] != theirs[theirs_n - i]) break
                        if (ours[ours_n - i] !~ /^[ \t{}()\[\],;]*$/) { real_conflict = 1; exit 1 }
                    }
                    for (i = 1; i <= ours_n; i++) print ours[i]
                    for (i = 1; i <= theirs_n; i++) print theirs[i]
                } else {
                    real_conflict = 1
                    exit 1
                }
            }
            # Read on from the side that was kept.
            lex_mode = hunk_mode
            for (i = 1; i <= ours_n; i++) go_code_depth(ours[i], 0)
            if (ours_n == 0) for (i = 1; i <= theirs_n; i++) go_code_depth(theirs[i], 0)
            # reset hunk buffers
            o_count = 0; t_count = 0; b_count = 0
        }
        BEGIN { state = 0; o_count = 0; t_count = 0; b_count = 0; real_conflict = 0; lex_mode = "" }
        # Marker detection is anchored at column 1 and requires the canonical
        # 7-character marker so we do not misfire on a "<<<<<<<" that appears
        # mid-content (rare, but be precise).
        /^<<<<<<< / {
            if (state != 0) { malformed = 1; exit 2 }
            state = 1; o_count = 0; t_count = 0; b_count = 0; in_base = 0
            hunk_mode = lex_mode
            next
        }
        /^\|\|\|\|\|\|\|/ {
            if (state != 1) { malformed = 1; exit 2 }
            in_base = 1
            next
        }
        /^=======$/ {
            if (state != 1) { malformed = 1; exit 2 }
            state = 2; in_base = 0
            next
        }
        /^>>>>>>> / {
            if (state != 2) { malformed = 1; exit 2 }
            flush_hunk()
            state = 0
            next
        }
        {
            if (state == 0) { go_code_depth($0, 0); print; next }
            if (state == 1) {
                if (in_base) { b_count++; next }   # diff3 base: counted, never emitted
                ours[++o_count] = $0; next
            }
            if (state == 2) { theirs[++t_count] = $0; next }
        }
        END {
            # unterminated conflict marker; a real_conflict exit already
            # left state non-zero and must keep its exit status 1.
            if (state != 0 && !real_conflict) { exit 2 }
            if (cross_block && !real_conflict && !malformed) { exit 3 }
        }
    ' "$path" > "$tmp" || awk_rc=$?
    if [[ $awk_rc -eq 0 || $awk_rc -eq 3 ]]; then
        # Resolved per the marker/hunk rules (3: with an unbalanced-brace side,
        # refused below once the parse checks have reported). For a *.go
        # file that is necessary but not sufficient: a union of two hunks that
        # are each a plausible edit can still be invalid Go (unbalanced brace)
        # or redeclare a top-level name, with zero markers left. Run the
        # *.go checks from the header's DESIGN item 3 (parse, then
        # duplicate top-level declarations) before accepting the resolution.
        if [[ $is_go -eq 1 ]]; then
            if ! command -v gofmt >/dev/null 2>&1; then
                echo "resolve_conflict_markers_in_file: $path: gofmt not found on PATH; cannot verify a Go resolution" >&2
                rm -f "$tmp"
                return 2
            fi
            local gofmt_err dup
            if ! gofmt_err="$(gofmt -e "$tmp" 2>&1 >/dev/null)"; then
                # The diagnostic quotes file content (untrusted): one line, no
                # control bytes, at most 300 characters.
                gofmt_err="$(printf '%s\n' "${gofmt_err%%$'\n'*}" | tr -d '\000-\010\013-\037\177' | cut -c1-300)"
                echo "resolve_conflict_markers_in_file: $path: resolved union is not valid Go: $gofmt_err" >&2
                rm -f "$tmp"
                return 1
            fi
            dup="$(go_duplicate_top_level_declaration "$tmp")" || { rm -f "$tmp"; return 2; }
            if [[ -n "$dup" ]]; then
                echo "resolve_conflict_markers_in_file: $path: resolved union redeclares top-level $dup" >&2
                rm -f "$tmp"
                return 1
            fi
            if [[ $awk_rc -eq 3 ]]; then
                echo "resolve_conflict_markers_in_file: $path: a side has unbalanced braces, literals or comments; the union could move lines across blocks" >&2
                rm -f "$tmp"
                return 1
            fi
        fi
        mv -f "$tmp" "$path"
        return 0
    else
        rm -f "$tmp"
        # rc==1 real conflict, rc==2 malformed; both mean "not trivially
        # resolvable" to the caller.
        return "$awk_rc"
    fi
}

# attempt_trivial_conflict_resolution
#
# Operates on the CURRENT git repo (cwd) that is mid-rebase/merge with
# conflicts. For every unmerged path it tries resolve_conflict_markers_in_file
# (choosing the keep-both policy per is_additive_keepboth_path) and `git add`s
# the file on success. Returns:
#   0  — every unmerged path was trivially resolved and staged. Caller can
#        `git rebase --continue` (or commit the merge).
#   1  — at least one path is a real conflict. Caller MUST abort and route.
#        Already-resolved files are left staged; the caller aborts the whole
#        rebase anyway, so partial staging is harmless.
#
# Conflict types we do NOT touch (always real → return 1): delete/modify,
# rename/rename, add/add of a binary file, submodule conflicts. These show up
# in `git status --porcelain` with codes other than the content-conflict codes
# we handle (UU, AA), or have no parseable text markers; we detect them and
# bail rather than guess.
attempt_trivial_conflict_resolution() {
    local any_real=0
    local resolved_count=0
    local porcelain
    porcelain="$(git status --porcelain 2>/dev/null)" || return 1

    # Unmerged entries have an XY status from this set:
    #   DD, AU, UD, UA, DU, AA, UU
    # We only attempt the two TEXT content-conflict shapes:
    #   UU = both modified, AA = both added.
    # Every other unmerged shape (delete/modify, rename, etc.) is a structural
    # conflict we refuse to auto-resolve.
    local line xy file
    while IFS= read -r line; do
        [[ -z "$line" ]] && continue
        xy="${line:0:2}"
        file="${line:3}"
        # `git status --porcelain` quotes paths with special chars; strip a
        # surrounding pair of double quotes if present (best-effort — quoted
        # paths are rare in the trees we maintain and a mismatch just routes).
        if [[ "$file" == \"*\" ]]; then
            file="${file#\"}"
            file="${file%\"}"
        fi
        case "$xy" in
            UU|AA)
                local policy=0
                if is_additive_keepboth_path "$file"; then
                    policy=1
                fi
                if resolve_conflict_markers_in_file "$file" "$policy"; then
                    git add -- "$file" >/dev/null 2>&1 || { any_real=1; break; }
                    resolved_count=$((resolved_count + 1))
                else
                    # Real conflict (or unreadable). Stop — caller routes.
                    any_real=1
                    break
                fi
                ;;
            DD|AU|UD|UA|DU)
                # Structural conflict — never auto-resolve.
                any_real=1
                break
                ;;
            *)
                # Not an unmerged entry (e.g. plain modified/added from the
                # rebase replay). Ignore — `git rebase --continue` handles it.
                :
                ;;
        esac
    done <<<"$porcelain"

    if (( any_real )); then
        return 1
    fi

    # Guard: if NOTHING was resolved but git still reports unmerged files, the
    # porcelain parse missed something — treat as real conflict, don't claim
    # success on an unresolved tree.
    if (( resolved_count == 0 )) && git ls-files --unmerged 2>/dev/null | grep -q .; then
        return 1
    fi

    # Final safety net: no conflict markers may remain in any tracked file.
    if git -c core.pager=cat grep -lE '^(<<<<<<< |=======$|>>>>>>> )' -- . >/dev/null 2>&1; then
        if git -c core.pager=cat grep -lE '^(<<<<<<< |=======$|>>>>>>> )' -- . 2>/dev/null | grep -q .; then
            return 1
        fi
    fi

    return 0
}

# ---------------------------------------------------------------------------
# Deployer-specific driver — NOT part of the ported classifier above; new for
# ga-gcy0cd / FR-5 / FR-6. Bounds the self-rebase to internally-authored
# branches: the deployer only ever holds builder/deployer-owned branches
# (contributor PRs are structurally out of the deployer's scope per
# prompts/deployer.md's own "never touch a contributor's work" guardrail), so
# this function does not re-derive fork/authorship — that separation is
# enforced by who calls it, not by a runtime check here. The contributor-fork
# rebase path stays exclusively maintainer-pr-review's
# attempt_rebase_against_base() in commands/run-pr.sh; this function must
# never be used as a substitute for that path.
# ---------------------------------------------------------------------------

# attempt_bounded_self_rebase <branch> [<base_ref>]
#
# Attempts a bounded, provably-trivial self-rebase of <branch> onto
# origin/<base_ref> (default: main) and, on success, force-with-lease-pushes
# the result. Assumes the CURRENT working tree (cwd) is already the
# deployer's checkout of <branch> — unlike maintainer-pr-review's
# attempt_rebase_against_base, this never clones or checks out a PR; the
# deployer is always already sitting in its own branch's worktree by the time
# the evaluate-gate step runs.
#
# On success (return 0), prints two lines to stdout for the caller to log to
# the bead notes for audit (FR-5's requirement):
#   BEFORE_SHA=<sha-before-rebase>
#   AFTER_SHA=<sha-after-rebase>
#
# Returns:
#   0  — rebased (trivial conflicts auto-resolved, or no conflicts at all)
#        and force-with-lease-pushed. BEFORE_SHA/AFTER_SHA printed to stdout.
#   20 — no-op: <branch> already contains origin/<base_ref>. Nothing to
#        rebase; caller should treat criterion 6 as already passing.
#   10 — setup failure: bad arguments, <branch> is a protected name
#        (main/master), cwd is not checked out to <branch>, the working tree
#        is dirty, or the fetch failed. Caller falls back to route-to-builder.
#   12 — real (non-trivial) conflict. The rebase was aborted and <branch> is
#        left exactly as it was before this call. Caller falls back to
#        route-to-builder — this is the "fall back to today's unchanged
#        behavior" path required by FR-6.
#   13 — rebased cleanly but the force-with-lease push was rejected (the
#        lease went stale — something else pushed to <branch> concurrently).
#        The local branch IS rebased but the remote is NOT updated. Caller
#        falls back to route-to-builder; the next gate cycle re-fetches and
#        retries from current state.
#   14 — rebased cleanly, but the pre-push bead-ownership/staleness guard
#        blocked the push (the bead was reassigned/closed/held/routed
#        elsewhere since this attempt began). The local branch IS rebased
#        but the remote is NOT updated. Caller falls back to
#        route-to-builder; this is the race ga-fip9ps.1 guards against.
attempt_bounded_self_rebase() {
    local branch="$1"
    local base_ref="${2:-main}"

    [[ -n "$branch" ]] || return 10
    case "$branch" in
        main|master) return 10 ;;  # never self-rebase a protected branch
    esac

    local current_branch
    current_branch="$(git symbolic-ref --short HEAD 2>/dev/null || git branch --show-current 2>/dev/null)"
    [[ -n "$current_branch" && "$current_branch" == "$branch" ]] || return 10

    # A dirty working tree is a setup failure, not something to negotiate.
    # Criterion 5 (clean tree) is evaluated separately and should already
    # guarantee this; a rebase into an unexpectedly dirty tree is unsafe.
    [[ -z "$(git status --porcelain 2>/dev/null)" ]] || return 10

    git fetch origin "$base_ref" >/dev/null 2>&1 || return 10

    local before_sha
    before_sha="$(git rev-parse HEAD 2>/dev/null)" || return 10

    # Snapshot our local knowledge of the remote branch's tip now, before any
    # rebase. Bare --force-with-lease resolves its expected value through the
    # remote's configured fetch refspec; when <branch> isn't covered by that
    # refspec (true for on-demand branches like this one — only base_ref and
    # validator refs are configured), git can reject the push as stale even
    # though this tracking ref is verified fresh. Passing the SHA explicitly
    # below sidesteps that refspec-mapping lookup while keeping the same
    # lease semantics: a genuine concurrent push still invalidates this
    # captured value and the push is still correctly rejected.
    local expected_remote_sha
    expected_remote_sha="$(git rev-parse --verify -q "refs/remotes/origin/$branch" 2>/dev/null)" || expected_remote_sha=""

    # Already on top of base? Then criterion 6's FAIL was stale — nothing to
    # rebase, no push needed.
    if git merge-base --is-ancestor "origin/$base_ref" HEAD 2>/dev/null; then
        return 20
    fi

    if git -c merge.conflictStyle=diff3 rebase "origin/$base_ref" >/dev/null 2>&1; then
        : # clean rebase, no conflicts at all — itself a trivial outcome
    else
        local steps=0 max_steps=50
        while :; do
            # Are we actually mid-rebase with conflicts? If the rebase
            # stopped for another reason, abort and route rather than guess.
            if [[ ! -d .git/rebase-merge && ! -d .git/rebase-apply ]]; then
                git rebase --abort >/dev/null 2>&1 || true
                return 12
            fi
            steps=$((steps + 1))
            if (( steps > max_steps )); then
                git rebase --abort >/dev/null 2>&1 || true
                return 12
            fi
            # attempt_trivial_conflict_resolution returns 0 only when EVERY
            # unmerged path was provably-trivially resolved + staged.
            if ! attempt_trivial_conflict_resolution; then
                git rebase --abort >/dev/null 2>&1 || true
                return 12   # real / non-trivial conflict
            fi
            # Continue the rebase with the staged resolutions. GIT_EDITOR=true
            # accepts the existing commit message non-interactively.
            if GIT_EDITOR=true git -c merge.conflictStyle=diff3 rebase --continue >/dev/null 2>&1; then
                break   # rebase finished cleanly
            fi
            # --continue returned non-zero: either the next commit also
            # conflicts (loop again) or a hard failure. The loop's top
            # re-checks for a rebase-in-progress and bails if not.
        done
    fi

    # Belt-and-suspenders: no conflict markers may remain anywhere.
    if git -c core.pager=cat grep -lE '^(<<<<<<< |=======$|>>>>>>> )' -- . 2>/dev/null | grep -q .; then
        git rebase --abort >/dev/null 2>&1 || true
        return 12
    fi

    # Bead ownership/staleness guard (ga-fip9ps.1): re-checks bd claim state
    # immediately before this force-with-lease push executes. A mayor
    # ruling (reassign/close/hold/reroute) that landed after this attempt
    # began must not be clobbered by a stale push.
    if ! assert_bead_still_claimed; then
        return 14
    fi

    # Force-push the rebased branch. --force-with-lease (NOT --force) keeps
    # us from clobbering a concurrent push to this same branch, using the
    # SHA captured above as the explicit expected value (see above).
    local lease_arg
    if [[ -n "$expected_remote_sha" ]]; then
        lease_arg="--force-with-lease=$branch:$expected_remote_sha"
    else
        lease_arg="--force-with-lease=$branch"
    fi
    if ! GIT_TERMINAL_PROMPT=0 git push "$lease_arg" origin "$branch" >/dev/null 2>&1; then
        return 13
    fi

    local after_sha
    after_sha="$(git rev-parse HEAD)"
    printf 'BEFORE_SHA=%s\nAFTER_SHA=%s\n' "$before_sha" "$after_sha"
    return 0
}
