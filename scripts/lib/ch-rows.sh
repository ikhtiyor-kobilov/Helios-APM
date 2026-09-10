#!/usr/bin/env bash
# Row counts for a ClickHouse database that mean the same thing on either side
# of a restore.
#
# Sourced by backup.sh and backup-verify.sh, both of which define `ch`. The rule
# lives here rather than in each of them because a counting rule that differs
# between the taker and the checker is a verifier that grades its own homework.
#
# system.tables.total_rows counts the rows physically present, duplicates a
# collapsing engine has not merged away included. For MergeTree that is the
# answer. For the collapsing engines it is not a quantity at all: it moves on
# its own with no writes, because merges run in the background. metric_series
# went from 97 rows to 73 between two counts taken a minute apart while this was
# being written, and nothing was inserted.
#
# A RESTORE writes fresh parts and merges them, so the restored copy holds the
# collapsed count while the live table it came from was still holding
# duplicates. The 2026-09-10 drill hit exactly this: metric_series restored 25
# rows against a recorded floor of 49 and was reported as data loss, on a backup
# that was complete. Seven of this schema's twelve tables are collapsing
# engines, so under real load that false alarm is the normal case, not an edge.
#
# The collapsing engines are therefore counted through FINAL, which is the same
# number whatever the merge state, and the rest keep the cheap metadata count.
#
# FINAL is wrapped in a subquery rather than written as `count() FROM t FINAL`:
# optimize_trivial_count_query answers the bare form out of part metadata on
# some versions, ignoring FINAL and handing back the raw count again.

# ch_row_counts <database> <key-prefix>
# Emits "<prefix><table>\t<rows>" per table, sorted, for every non-view table.
ch_row_counts() {
  local db="$1" prefix="$2" sql="" name engine

  while IFS=$'\t' read -r name engine; do
    [ -n "$name" ] || continue
    [ -z "$sql" ] || sql+=" UNION ALL "
    case "$engine" in
      *Replacing*|*Collapsing*|*Summing*|*Aggregating*)
        sql+="SELECT '${prefix}${name}' AS t, toString(count()) AS n FROM (SELECT 1 FROM \`${db}\`.\`${name}\` FINAL)"
        ;;
      *)
        sql+="SELECT '${prefix}${name}' AS t, toString(count()) AS n FROM \`${db}\`.\`${name}\`"
        ;;
    esac
    # The table list is read into this loop from a process substitution rather
    # than a pipe: `docker compose exec -T` eats the caller's stdin, so a piped
    # loop loses its list to the first query it runs.
  done < <(ch --query "SELECT name, engine FROM system.tables WHERE database = '${db}' AND engine NOT LIKE '%View%' ORDER BY name FORMAT TSV" | tr -d '\r')

  [ -n "$sql" ] || return 0
  ch --query "SELECT concat(t, '\t', n) FROM (${sql}) ORDER BY t FORMAT TSVRaw" | tr -d '\r'
}
