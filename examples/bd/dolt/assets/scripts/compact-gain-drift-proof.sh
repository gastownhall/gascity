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
# A table the flatten reverted to its snapshot value shows no drift against
# the snapshot, so with P past the snapshot the caller also proves every table
# diff_summary_tables names between the snapshot and P, schema-only changes
# included. A diff from P cannot see the flatten put back a row or a table the
# writer deleted, so flatten_kept_writer_changes proves those separately.
# The flatten orphans both candidate commits, so run.sh pins each one to an
# evidence branch, and P names that branch when one exists. Row diffs miss a
# schema loss with every row intact, so flatten_window_schema_preserved proves
# the schema over the same window.
#
# Every helper uses `_xx_`-prefixed locals (run.sh is POSIX sh with live
# globals such as `db` and `head`) and fails closed (non-zero) on a missing
# argument, invalid input, a probe failure or a non-numeric result.
#
# Depends on `dolt_query`, `query_single_cell`, `emit_error_file` and
# `valid_table_name` from run.sh.

# commit_is_ancestor <db> <ancestor> <descendant>
# Returns 0 when <ancestor> is in <descendant>'s history and 1 when the probe
# proves it is not. Returns 2 when that cannot be decided: an empty or
# non-alphanumeric hash (both are interpolated into SQL and may come from a
# marker file), a failed probe (a commit auto-GC collected fails with "target
# commit not found") or a non-numeric result. Equal hashes need no query.
# Otherwise the bounded two-dot DOLT_LOG('<descendant>..<ancestor>') must list
# no commit, meaning <ancestor> adds nothing <descendant> lacks.
commit_is_ancestor() {
  _ca_db="$1"
  _ca_ancestor="$2"
  _ca_descendant="$3"
  case "$_ca_ancestor" in ''|*[!A-Za-z0-9]*) return 2 ;; esac
  case "$_ca_descendant" in ''|*[!A-Za-z0-9]*) return 2 ;; esac
  [ "$_ca_ancestor" = "$_ca_descendant" ] && return 0
  _ca_missing=$(query_single_cell "$_ca_db" \
    "ancestry probe failed for ancestor=$_ca_ancestor descendant=$_ca_descendant" \
    "SELECT COUNT(*) FROM (SELECT 1 FROM DOLT_LOG('$_ca_descendant..$_ca_ancestor') LIMIT 1) AS t") || return 2
  case "$_ca_missing" in
    0) return 0 ;;
    ''|*[!0-9]*) return 2 ;;
  esac
  return 1
}

# resolve_flatten_proof_base <db> <preflight_head> <pre_reset_head> [<preflight_ref>] [<pre_reset_ref>]
# Prints P, the base of the flatten-window proof, and returns 0. An empty
# <pre_reset_head> (failed probe) or one equal to <preflight_head> gives the
# snapshot: <preflight_ref> when given, else <preflight_head>. A
# <pre_reset_head> that descends from <preflight_head> gives <pre_reset_ref>
# when given, else <pre_reset_head>. Each ref is the evidence branch pinning
# its commit: the flatten orphans both commits, and auto-GC collects an
# unpinned one, after which its raw hash no longer resolves. Ancestry is
# checked on the raw hashes, which resolve while a branch pins them. Prints
# nothing and returns 1 when <pre_reset_head> provably does not descend from
# <preflight_head>, and 2 when that cannot be decided (commit_is_ancestor) or
# <preflight_head> is empty.
resolve_flatten_proof_base() {
  _rp_db="$1"
  _rp_preflight="$2"
  _rp_pre_reset="$3"
  _rp_preflight_ref="${4:-$2}"
  _rp_pre_reset_ref="${5:-$3}"
  [ -n "$_rp_preflight" ] || return 2
  if [ -z "$_rp_pre_reset" ] || [ "$_rp_pre_reset" = "$_rp_preflight" ]; then
    printf '%s' "$_rp_preflight_ref"
    return 0
  fi
  _rp_rc=0
  commit_is_ancestor "$_rp_db" "$_rp_preflight" "$_rp_pre_reset" || _rp_rc=$?
  [ "$_rp_rc" -eq 0 ] || return "$_rp_rc"
  printf '%s' "$_rp_pre_reset_ref"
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

# table_list_query <db> <label> <sql>
# Runs <sql>, whose one column names tables, prints the names space-separated
# and returns 0. An empty result prints nothing. Prints nothing and returns 1
# on a failed probe (logged as "<label> table list probe failed", with Dolt's
# error) or a name valid_table_name refuses, so no caller proves part of the
# list. The caller validates everything it interpolates into <sql>.
table_list_query() {
  _tl_db="$1"
  _tl_label="$2"
  _tl_sql="$3"
  _tl_tmp=$(mktemp)
  _tl_err=$(mktemp)
  if ! dolt_query "$_tl_db" "$_tl_sql" > "$_tl_tmp" 2>"$_tl_err"; then
    printf 'compact: db=%s %s table list probe failed\n' "$_tl_db" "$_tl_label" >&2
    emit_error_file "$_tl_db" "$_tl_err"
    rm -f "$_tl_tmp" "$_tl_err"
    return 1
  fi
  rm -f "$_tl_err"
  _tl_names=$(awk 'NR>=4 && /^\|/ {gsub(/^\| | \|$/, ""); gsub(/ /, ""); if ($0 != "") print}' "$_tl_tmp")
  rm -f "$_tl_tmp"
  _tl_list=""
  for _tl_t in $_tl_names; do
    valid_table_name "$_tl_t" || return 1
    _tl_list="${_tl_list:+$_tl_list }$_tl_t"
  done
  printf '%s' "$_tl_list"
}

# diff_stat_tables <db> <from> <to>
# Prints the tables DOLT_DIFF_STAT('<from>', '<to>') names, the tables whose
# rows changed, space-separated, and returns 0. An empty diff prints nothing.
# <from> and <to> are interpolated into SQL and may come from a marker file,
# so both must be non-empty [A-Za-z0-9_-] refs: a commit hash, or a pinned
# evidence branch, whose name embeds a database name that valid_database_name
# allows to contain '-'. Prints nothing and returns 1 on an invalid ref, and
# as table_list_query does.
diff_stat_tables() {
  _dt_db="$1"
  _dt_from="$2"
  _dt_to="$3"
  case "$_dt_from" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  case "$_dt_to" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  table_list_query "$_dt_db" "DOLT_DIFF_STAT($_dt_from..$_dt_to)" \
    "SELECT table_name FROM DOLT_DIFF_STAT('$_dt_from', '$_dt_to')"
}

# diff_summary_tables <db> <from> <to> <present|gone>
# Prints tables DOLT_DIFF_SUMMARY('<from>', '<to>') names, space-separated,
# and returns 0. Unlike DOLT_DIFF_STAT it also names a table whose only change
# is its schema: an index, a CHECK constraint, a column default or a column
# rename. present prints every changed table that exists at <to> (created,
# altered or renamed to); gone prints every table that existed at <from> and
# does not at <to> (dropped or renamed away). Refs follow diff_stat_tables'
# rules. Prints nothing and returns 1 on an invalid ref or side, and as
# table_list_query does.
diff_summary_tables() {
  _dy_db="$1"
  _dy_from="$2"
  _dy_to="$3"
  case "$_dy_from" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  case "$_dy_to" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  _dy_side="${4:-}"
  _dy_summary="DOLT_DIFF_SUMMARY('$_dy_from', '$_dy_to')"
  case "$_dy_side" in
    present)
      _dy_sql="SELECT DISTINCT to_table_name FROM $_dy_summary WHERE to_table_name <> ''"
      ;;
    gone)
      _dy_sql="SELECT DISTINCT from_table_name FROM $_dy_summary WHERE from_table_name <> '' AND from_table_name NOT IN (SELECT to_table_name FROM $_dy_summary WHERE to_table_name <> '')"
      ;;
    *) return 1 ;;
  esac
  table_list_query "$_dy_db" "DOLT_DIFF_SUMMARY($_dy_from..$_dy_to) $_dy_side" "$_dy_sql"
}

# flatten_kept_writer_changes <db> <snapshot> <base> <flatten> <present> <gone>
# Proves the flatten commit <flatten> kept two kinds of change a writer
# committed between <snapshot> and <base> (P, past the snapshot), which the
# row and schema proofs over <base>..<flatten> cannot see undone. <present>
# and <gone> list the writer's tables, space-separated, as diff_summary_tables
# prints them for <snapshot>..<base>.
# - Deleted rows: from <base>, a row the writer deleted and the flatten put
#   back is an `added` row, which diff_is_additive_only and
#   flatten_window_preserved allow. Once <base>..<flatten> is proven
#   additive-only, every row at <base> is at <flatten>, so for each <present>
#   table the rows_deleted count over DOLT_DIFF_STAT('<snapshot>', '<flatten>',
#   '<t>') must equal the count over DOLT_DIFF_STAT('<snapshot>', '<base>',
#   '<t>'). A smaller count means the flatten put a deleted row back. Run the
#   additive-only proof first.
# - Dropped tables: a <gone> table does not exist at <base>, so the schema
#   proof, which checks tables that existed at the window start, cannot see
#   the flatten bring it back, and DOLT_DIFF cannot diff a table absent at
#   both ends. DOLT_SCHEMA_DIFF('<base>', '<flatten>', '<t>') must have no
#   row: the table is still absent at <flatten>.
# Refs follow diff_stat_tables' rules and each table must pass
# valid_table_name. Fails closed (non-zero) on invalid input, a failed probe
# or a non-numeric count, and sets writer_changes_failure naming the table and
# the check that failed, for logging only.
flatten_kept_writer_changes() {
  _wk_db="$1"
  _wk_snapshot="$2"
  _wk_base="$3"
  _wk_flatten="$4"
  _wk_present="${5:-}"
  _wk_gone="${6:-}"
  writer_changes_failure="refused ref in window ${_wk_snapshot:-<empty>}..${_wk_base:-<empty>}..${_wk_flatten:-<empty>}"
  for _wk_ref in "$_wk_snapshot" "$_wk_base" "$_wk_flatten"; do
    case "$_wk_ref" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  done
  for _wk_t in $_wk_present; do
    writer_changes_failure="table=$_wk_t: DOLT_DIFF_STAT($_wk_snapshot..$_wk_flatten) shows fewer deleted rows than DOLT_DIFF_STAT($_wk_snapshot..$_wk_base), so the flatten put back a row the writer deleted, or the probe failed"
    valid_table_name "$_wk_t" || return 1
    _wk_kept=$(query_single_cell "$_wk_db" "deleted-row probe failed for table=$_wk_t over $_wk_snapshot..$_wk_flatten" \
      "SELECT COALESCE(SUM(rows_deleted), 0) FROM DOLT_DIFF_STAT('$_wk_snapshot', '$_wk_flatten', '$_wk_t')") || return 1
    _wk_deleted=$(query_single_cell "$_wk_db" "deleted-row probe failed for table=$_wk_t over $_wk_snapshot..$_wk_base" \
      "SELECT COALESCE(SUM(rows_deleted), 0) FROM DOLT_DIFF_STAT('$_wk_snapshot', '$_wk_base', '$_wk_t')") || return 1
    case "$_wk_kept" in ''|*[!0-9]*) return 1 ;; esac
    [ "$_wk_kept" = "$_wk_deleted" ] || return 1
  done
  for _wk_t in $_wk_gone; do
    writer_changes_failure="table=$_wk_t: the writer dropped or renamed the table away and DOLT_SCHEMA_DIFF($_wk_base..$_wk_flatten) shows it back, or the probe failed"
    valid_table_name "$_wk_t" || return 1
    _wk_back=$(query_single_cell "$_wk_db" "dropped-table probe failed for table=$_wk_t over $_wk_base..$_wk_flatten" \
      "SELECT COUNT(*) FROM DOLT_SCHEMA_DIFF('$_wk_base', '$_wk_flatten', '$_wk_t')") || return 1
    [ "$_wk_back" = "0" ] || return 1
  done
  writer_changes_failure=""
  return 0
}

# flatten_window_preserved <db> <from> <to>
# Returns 0 iff DOLT_DIFF_STAT('<from>', '<to>') shows no deleted and no
# modified row in any table: every row at <from> survived to <to> unchanged.
# An empty diff preserves every row. DOLT_DIFF_STAT compares rows only, so a
# caller proves the schema separately (flatten_window_schema_preserved).
# <from> and <to> follow diff_stat_tables' rules. Sets flatten_window_tables
# to the tables the diff names, for logging.
flatten_window_preserved() {
  _fp_db="$1"
  _fp_from="$2"
  _fp_to="$3"
  flatten_window_tables=""
  _fp_tables=$(diff_stat_tables "$_fp_db" "$_fp_from" "$_fp_to") || return 1
  for _fp_t in $_fp_tables; do
    flatten_window_tables="${flatten_window_tables:+$flatten_window_tables }$_fp_t"
    for _fp_col in rows_deleted rows_modified; do
      _fp_n=$(query_single_cell "$_fp_db" "flatten window $_fp_col probe failed for table=$_fp_t" \
        "SELECT $_fp_col FROM DOLT_DIFF_STAT('$_fp_from', '$_fp_to', '$_fp_t')") || return 1
      [ "$_fp_n" = "0" ] || return 1
    done
  done
  return 0
}

# flatten_window_schema_preserved <db> <from> <to> [<space-separated tables>]
# Returns 0 iff DOLT_SCHEMA_DIFF('<from>', '<to>') shows no table that existed
# at <from> dropped, renamed or altered. Row diffs (DOLT_DIFF, DOLT_DIFF_STAT)
# miss a schema loss with every row intact, such as a dropped index,
# constraint or column or a changed primary key, so only this check catches
# it. A table created inside the window has an empty from_table_name: it loses
# nothing and is allowed. With a table list only those tables are checked;
# without one, every table in the window is. <from> and <to> follow
# diff_stat_tables' rules and each listed table must pass valid_table_name.
# Fails closed (non-zero) on invalid input, a probe failure or a non-zero or
# non-numeric count, and records the table it failed on, or <window> for the
# whole-window check, in flatten_window_schema_failed_table for logging only.
flatten_window_schema_preserved() {
  _fs_db="$1"
  _fs_from="$2"
  _fs_to="$3"
  _fs_targets="${4:-<window>}"
  flatten_window_schema_failed_table=""
  case "$_fs_from" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  case "$_fs_to" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
  for _fs_t in $_fs_targets; do
    flatten_window_schema_failed_table="$_fs_t"
    if [ "$_fs_t" = "<window>" ]; then
      _fs_args="'$_fs_from', '$_fs_to'"
    else
      valid_table_name "$_fs_t" || return 1
      _fs_args="'$_fs_from', '$_fs_to', '$_fs_t'"
    fi
    _fs_n=$(query_single_cell "$_fs_db" "flatten window schema probe failed for $_fs_t" \
      "SELECT COUNT(*) FROM DOLT_SCHEMA_DIFF($_fs_args) WHERE from_table_name <> ''") || return 1
    [ "$_fs_n" = "0" ] || return 1
  done
  flatten_window_schema_failed_table=""
  return 0
}
