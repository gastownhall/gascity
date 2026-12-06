#!/bin/sh
# compact-gain-drift-proof.sh — row-preservation proofs for post-flatten
# verify drift: the Option A gain+drift proof (gastownhall/gascity#2846) and
# the flatten-window proofs for a writer committed before the reset (#6245).
#
# When verify_counts sees a table gain rows AND its value hash drift, the
# safety property at stake ("pre-flight rows remain reachable") cannot be
# inferred from HEAD movement alone: a concurrent writer whose commit is
# ABSORBED into the flatten commit moves no HEAD, so the HEAD-proven gate
# misses it and a benign race is hard-quarantined — which then blocks all
# future GC of a busy DB (the memory-exhaustion failure the code calls out).
#
# This proves preservation DIRECTLY: for each gained+drifted table, diff the
# pre-flight snapshot HEAD against the flatten commit. If the only change is
# `added` rows (no `removed`/`modified`), every pre-flight row survived and the
# gain is concurrent-writer data — defer, exactly as the HEAD-proven path does.
# It is strictly more rigorous than the HEAD proxy: it proves reachability
# instead of inferring it. Any removed/modified row, or any probe failure,
# fails closed and falls through to quarantine.
#
# A HEAD-proven writer that commits after the pre-flight snapshot but before
# the flatten's reset has its commit folded into the flatten, so a diff from
# the snapshot reports the writer's own UPDATEs as modified rows. The
# flatten-window helpers below isolate the flatten's own effect instead:
# resolve_flatten_proof_base picks P, the pre-reset HEAD when it descends from
# the snapshot HEAD (else the snapshot), and the proofs diff P against the
# flatten commit. Rows the writer committed are then compared against the
# writer's values, so a flatten that reverted or dropped them still fails.
#
# Every helper uses `_xx_`-prefixed locals (run.sh is POSIX sh with live
# globals such as `db` and `head`) and fails closed (non-zero) on a missing
# argument, invalid input, a probe failure or a non-numeric result.
#
# Depends on `dolt_query`, `query_single_cell` and `valid_table_name` from run.sh.

# commit_is_ancestor <db> <ancestor> <descendant>
# Returns 0 iff <ancestor> is in <descendant>'s history. Both must be non-empty
# alphanumeric commit hashes: they are interpolated into SQL and may come from
# a marker file. Equal hashes need no query. Otherwise the bounded two-dot
# DOLT_LOG('<descendant>..<ancestor>') must list no commit, meaning <ancestor>
# adds nothing <descendant> lacks.
commit_is_ancestor() {
  _ca_db="$1"
  _ca_ancestor="$2"
  _ca_descendant="$3"
  case "$_ca_ancestor" in ''|*[!A-Za-z0-9]*) return 1 ;; esac
  case "$_ca_descendant" in ''|*[!A-Za-z0-9]*) return 1 ;; esac
  [ "$_ca_ancestor" = "$_ca_descendant" ] && return 0
  if ! _ca_missing=$(query_single_cell "$_ca_db" \
    "ancestry probe failed for ancestor=$_ca_ancestor descendant=$_ca_descendant" \
    "SELECT COUNT(*) FROM (SELECT 1 FROM DOLT_LOG('$_ca_descendant..$_ca_ancestor') LIMIT 1) AS t"); then
    return 1
  fi
  [ "$_ca_missing" = "0" ]
}

# resolve_flatten_proof_base <db> <preflight_head> <pre_reset_head> [<preflight_ref>]
# Prints P, the base of the flatten-window proof. An empty <preflight_head>
# fails. An empty <pre_reset_head> (failed probe) or one equal to
# <preflight_head> gives the snapshot: <preflight_ref> when given (the pinned
# evidence branch, which survives the flatten orphaning the raw commit), else
# <preflight_head>. Otherwise P is <pre_reset_head> when it descends from
# <preflight_head>, and the call fails when it does not or the probe fails.
resolve_flatten_proof_base() {
  _rp_db="$1"
  _rp_preflight="$2"
  _rp_pre_reset="$3"
  _rp_preflight_ref="${4:-$2}"
  [ -n "$_rp_preflight" ] || return 1
  if [ -z "$_rp_pre_reset" ] || [ "$_rp_pre_reset" = "$_rp_preflight" ]; then
    printf '%s' "$_rp_preflight_ref"
    return 0
  fi
  commit_is_ancestor "$_rp_db" "$_rp_preflight" "$_rp_pre_reset" || return 1
  printf '%s' "$_rp_pre_reset"
}

# diff_is_additive_only <db> <from_head> <to_head> <table>
# Returns 0 iff the table's <from>..<to> content diff contains only `added`
# rows. Returns non-zero (fail closed) if either commit endpoint is missing,
# the table name is missing or invalid, the diff probe fails or returns a
# non-numeric result, or the table shows removed/modified rows. Shared by the
# gain+drift preservation proof and the committed-root drift proof's
# first-committed table case (run.sh db_root_drift_within_verified_tables).
diff_is_additive_only() {
  _da_db="$1"
  _da_from="$2"
  _da_to="$3"
  _da_t="$4"
  # Without both commit endpoints there is nothing to diff against — fail closed.
  [ -n "$_da_from" ] && [ -n "$_da_to" ] && [ -n "$_da_t" ] || return 1
  valid_table_name "$_da_t" || return 1
  # Count rows that are NOT purely additive between the two commits. Zero means
  # every row present at <from> is reachable unchanged at <to> and the only
  # change was added rows.
  if ! _da_nonadded=$(query_single_cell "$_da_db" \
    "preservation diff probe failed for table=$_da_t" \
    "SELECT COUNT(*) FROM DOLT_DIFF('$_da_from', '$_da_to', '$_da_t') WHERE diff_type <> 'added'"); then
    return 1
  fi
  case "$_da_nonadded" in
    0) return 0 ;;             # only added rows — this table's <from> rows preserved
    ''|*[!0-9]*) return 1 ;;   # empty/non-numeric probe result — fail closed
    *) return 1 ;;             # one or more removed/modified rows — not preservable
  esac
}

# gain_drift_is_additive_only <db> <from_head> <to_head> <space-separated tables>
# Returns 0 iff every listed table's <from>..<to> content diff contains only
# `added` rows. Returns non-zero (fail closed) if the table list is empty or
# any table fails diff_is_additive_only. Records the first failing table in
# gain_drift_failed_table (empty otherwise) for logging only.
gain_drift_is_additive_only() {
  _gd_db="$1"
  _gd_from="$2"
  _gd_to="$3"
  _gd_tables="$4"
  _gd_seen=0
  gain_drift_failed_table=""
  for _gd_t in $_gd_tables; do
    _gd_seen=1
    if ! diff_is_additive_only "$_gd_db" "$_gd_from" "$_gd_to" "$_gd_t"; then
      gain_drift_failed_table="$_gd_t"
      return 1
    fi
  done
  # An empty table list is not a proof of preservation.
  [ "$_gd_seen" = "1" ] || return 1
  return 0
}

# flatten_window_preserved <db> <from> <to>
# Returns 0 iff DOLT_DIFF_STAT('<from>', '<to>') shows no deleted and no
# modified row in any table: every row at <from> survived to <to> unchanged.
# An empty diff is preserved. <from> and <to> are interpolated into SQL and may
# come from a marker file, so both must be non-empty [A-Za-z0-9_-] refs: a
# commit hash, or the pinned evidence branch, whose name embeds a database name
# that valid_database_name allows to contain '-'. Sets flatten_window_tables to
# the tables the diff names, for logging.
flatten_window_preserved() {
  _fp_db="$1"
  _fp_from="$2"
  _fp_to="$3"
  flatten_window_tables=""
  case "$_fp_from" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  case "$_fp_to" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  _fp_tmp=$(mktemp)
  if ! dolt_query "$_fp_db" \
    "SELECT table_name FROM DOLT_DIFF_STAT('$_fp_from', '$_fp_to')" \
    > "$_fp_tmp" 2>/dev/null; then
    rm -f "$_fp_tmp"
    return 1
  fi
  _fp_tables=$(awk 'NR>=4 && /^\|/ {gsub(/^\| | \|$/, ""); gsub(/ /, ""); if ($0 != "") print}' "$_fp_tmp")
  rm -f "$_fp_tmp"
  for _fp_t in $_fp_tables; do
    valid_table_name "$_fp_t" || return 1
    flatten_window_tables="${flatten_window_tables:+$flatten_window_tables }$_fp_t"
    for _fp_col in rows_deleted rows_modified; do
      _fp_n=$(query_single_cell "$_fp_db" "flatten window $_fp_col probe failed for table=$_fp_t" \
        "SELECT $_fp_col FROM DOLT_DIFF_STAT('$_fp_from', '$_fp_to', '$_fp_t')") || return 1
      [ "$_fp_n" = "0" ] || return 1
    done
  done
  return 0
}
