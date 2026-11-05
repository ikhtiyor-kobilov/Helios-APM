#!/bin/sh
# Reminds whoever pushed that a user-facing change usually deserves a line in
# the console's "What's new" (web/console/src/whatsnew/entries.ts).
#
#   sh scripts/whats-new-reminder.sh <base> <head>
#
# A reminder and never a gate: it always exits 0. Plenty of feat and fix commits
# change nothing a reader can notice, so only a person can tell which ones need
# an entry, and a pipeline that demanded one would get entries nobody needed.
set -u
ENTRIES=web/console/src/whatsnew/entries.ts
base=${1:-}
head=${2:-HEAD}

# No usable base: the first push of a branch, or one the runner cannot see.
if [ -z "$base" ] || ! git cat-file -e "$base^{commit}" 2>/dev/null; then
  exit 0
fi

# CI and test fixes are nobody's news.
commits=$(git log --format='%h %s' "$base..$head" |
  grep -E '^[0-9a-f]+ (feat|fix)(\(|:|!)' |
  grep -Ev '^[0-9a-f]+ [a-z]+\((ci|test|docs)\)')
[ -n "$commits" ] || exit 0

git diff --quiet "$base" "$head" -- "$ENTRIES" || exit 0

echo "::warning file=$ENTRIES::These commits add no \"What's new\" entry. If a reader will notice them, add one."
echo "$commits"
exit 0
