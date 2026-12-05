#!/bin/sh
# compact-gain-drift-proof.sh — row-preservation proofs for the post-flatten
# integrity defers (gastownhall/gascity#2846, #6245).
#
# When verify_counts sees a table gain rows AND its value hash drift, the
# safety property at stake ("pre-flight rows remain reachable") cannot be
# inferred from HEAD movement alone: a concurrent writer whose commit is
# ABSORBED into the flatten commit moves no HEAD, so the HEAD-proven gate
# misses it and a benign race is hard-quarantined — which then blocks all
# future GC of a busy DB (the memory-exhaustion failure the code calls out).
#
# diff_is_additive_only proves preservation DIRECTLY: for each drifted table,
# diff one commit against another. If the only change is `added` rows (no
# `removed`/`modified`), every <from> row survived and the change is
# concurrent-writer data — defer, exactly as the HEAD-proven path does. It is
# strictly more rigorous than the HEAD proxy: it proves reachability instead
# of inferring it. Any removed/modified row, or any probe failure, fails
# closed and falls through to quarantine.
#
# Which commits the proof should diff is itself load-bearing (#6245 path 2):
# a writer whose commit landed between the pre-flight snapshot and the
# pre-reset HEAD probe had its UPDATE absorbed into the flatten commit, so
# diffing from the pre-flight snapshot shows the writer's own rows as
# modifications and fails a benign race. resolve_flatten_proof_base picks the
# correct base — the pre-reset HEAD when it descends from the snapshot,
# otherwise the snapshot itself — and commit_is_ancestor is the ancestry
# check that decision fail-closes on.
#
# Depends on `query_single_cell`, `valid_table_name` and `dolt_query` from
# run.sh.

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
# gain_drift_failed_table for logging; the value is empty when the proof
# succeeds or the list itself was empty.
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

# commit_is_ancestor <db> <ancestor> <descendant>
# Returns 0 iff <ancestor> is an ancestor of (or equals) <descendant> in
# <db>'s commit graph. Both arguments must be non-empty alphanumeric commit
# hashes — this rejects SQL metacharacters before interpolation, which
# matters because quarantine-marker values are file input. Equal hashes are
# ancestors without a query. Otherwise the bounded two-dot
# DOLT_LOG('<descendant>..<ancestor>') count must be 0: no commit is then
# reachable from <ancestor> but not <descendant>. A probe failure, a
# non-numeric result, or any non-zero count fails closed (non-zero return).
commit_is_ancestor() {
  _ca_db="$1"
  _ca_ancestor="$2"
  _ca_descendant="$3"
  [ -n "$_ca_ancestor" ] && [ -n "$_ca_descendant" ] || return 1
  case "$_ca_ancestor" in ''|*[!A-Za-z0-9]*) return 1 ;; esac
  case "$_ca_descendant" in ''|*[!A-Za-z0-9]*) return 1 ;; esac
  [ "$_ca_ancestor" = "$_ca_descendant" ] && return 0
  _ca_count=$(query_single_cell "$_ca_db" "ancestry probe failed for $_ca_ancestor..$_ca_descendant" \
    "SELECT COUNT(*) FROM (SELECT 1 FROM DOLT_LOG('$_ca_descendant..$_ca_ancestor') LIMIT 1) AS t") || return 1
  case "$_ca_count" in
    0) return 0 ;;
    *) return 1 ;;             # non-empty, non-numeric or non-zero — not a proven ancestor
  esac
}

# resolve_flatten_proof_base <db> <preflight> <pre_reset> — print the commit
# the flatten-window preservation proof must diff from: the pre-reset HEAD
# when a writer moved HEAD between the pre-flight snapshot and the pre-reset
# probe (the writer's own commits are then the baseline the flatten is judged
# against — its absorbed UPDATE must not count against the proof), otherwise
# the pre-flight snapshot itself. An empty pre_reset (failed probe) means no
# proven movement and falls back to the snapshot. Fails closed (non-zero, no
# output) on an empty preflight, or when a moved pre-reset HEAD does not
# descend from the snapshot: a diverged history is not a writer race this
# proof can judge.
resolve_flatten_proof_base() {
  _rf_db="$1"
  _rf_preflight="$2"
  _rf_pre_reset="$3"
  [ -n "$_rf_preflight" ] || return 1
  if [ -z "$_rf_pre_reset" ] || [ "$_rf_pre_reset" = "$_rf_preflight" ]; then
    printf '%s' "$_rf_preflight"
    return 0
  fi
  commit_is_ancestor "$_rf_db" "$_rf_preflight" "$_rf_pre_reset" || return 1
  printf '%s' "$_rf_pre_reset"
  return 0
}

# flatten_window_preserved <db> <from_head> <to_head> — prove the flatten
# window itself is content-preserving: every table DOLT_DIFF_STAT reports
# between the two heads has rows_deleted=0 AND rows_modified=0, so the window
# only ever added rows. The quarantine auto-clear path (#6245 path 2) judges
# exactly this window — the base resolved by resolve_flatten_proof_base to
# the flatten commit the marker recorded — because writers that commit AFTER
# the flatten commit dirty every window ending at the current HEAD forever,
# and a proof anchored there can never confirm again no matter how benign the
# race was. An empty drifted-table list is preserved (the window changed
# nothing), unlike diff_stat_preserved_tables where an empty list is no
# proof. Sets flatten_window_tables to the space-joined list of drifted
# tables proven clean (empty when none drifted). Fails closed (non-zero,
# flatten_window_tables empty) on a missing/invalid endpoint (both are
# quarantine-marker file input interpolated into SQL, so they must be plain
# alphanumeric hashes), a table-list probe failure, an invalid table name,
# a per-table probe failure, a non-numeric result, or any deleted/modified
# row count above zero.
flatten_window_preserved() {
  _fw_db="$1"
  _fw_from="$2"
  _fw_to="$3"
  flatten_window_tables=""
  [ -n "$_fw_from" ] && [ -n "$_fw_to" ] || return 1
  case "$_fw_from" in ''|*[!A-Za-z0-9]*) return 1 ;; esac
  case "$_fw_to" in ''|*[!A-Za-z0-9]*) return 1 ;; esac
  _fw_stat_tmp=$(mktemp)
  if ! dolt_query "$_fw_db" \
    "SELECT table_name FROM DOLT_DIFF_STAT('$_fw_from', '$_fw_to')" \
    > "$_fw_stat_tmp" 2>/dev/null; then
    rm -f "$_fw_stat_tmp"
    return 1
  fi
  _fw_tables=$(awk 'NR>=4 && /^\|/ {gsub(/^\| | \|$/, ""); gsub(/ /, ""); if ($0 != "") print}' "$_fw_stat_tmp")
  rm -f "$_fw_stat_tmp"
  for _fw_t in $_fw_tables; do
    valid_table_name "$_fw_t" || return 1
    _fw_deleted=$(query_single_cell "$_fw_db" "flatten window rows_deleted probe failed for table=$_fw_t" \
      "SELECT rows_deleted FROM DOLT_DIFF_STAT('$_fw_from', '$_fw_to', '$_fw_t')") || return 1
    case "$_fw_deleted" in
      ''|*[!0-9]*) return 1 ;;
    esac
    _fw_modified=$(query_single_cell "$_fw_db" "flatten window rows_modified probe failed for table=$_fw_t" \
      "SELECT rows_modified FROM DOLT_DIFF_STAT('$_fw_from', '$_fw_to', '$_fw_t')") || return 1
    case "$_fw_modified" in
      ''|*[!0-9]*) return 1 ;;
    esac
    [ "$_fw_deleted" -eq 0 ] && [ "$_fw_modified" -eq 0 ] || return 1
    flatten_window_tables="$flatten_window_tables $_fw_t"
  done
  return 0
}
