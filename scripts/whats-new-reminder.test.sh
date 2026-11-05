#!/bin/sh
# Drives whats-new-reminder.sh against a throwaway repository.
#   make test-scripts
set -u
SCRIPT="$(cd "$(dirname "$0")" && pwd)/whats-new-reminder.sh"
FAILED=0
repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
cd "$repo" || exit 1

git init -q .
git config user.email test@example.com
git config user.name test
git config core.autocrlf false
commit() { # file subject
  mkdir -p "$(dirname "$1")"
  echo "$2" >>"$1"
  git add -A
  git commit -qm "$2"
}
check() { # want-warning? code output name
  warned=no
  case "$3" in *::warning*) warned=yes ;; esac
  if [ "$2" = 0 ] && [ "$warned" = "$1" ]; then
    echo "ok   $4"
  else
    echo "FAIL $4: exit $2, warned $warned, want $1"
    FAILED=1
  fi
}
run() { # base
  out=$(sh "$SCRIPT" "$1" HEAD 2>&1)
  code=$?
}

commit README 'chore: start'
base=$(git rev-parse HEAD)

commit a.go 'feat(api): something a reader sees'
run "$base"; check yes "$code" "$out" 'a feat with no entry is reminded of'

commit web/console/src/whatsnew/entries.ts 'docs: the entry for it'
run "$base"; check no "$code" "$out" 'an entry in the range quiets it'

base=$(git rev-parse HEAD)
commit b.go 'fix(ci): the runner image'
commit c.go 'fix(test): a flaky wait'
commit d.go 'chore: tidy'
run "$base"; check no "$code" "$out" 'CI, test and chore commits are nobody'"'"'s news'

commit e.go 'fix: a bug a reader hit'
run "$base"; check yes "$code" "$out" 'an unscoped fix is reminded of'

run 0000000000000000000000000000000000000000; check no "$code" "$out" 'a base the repository does not have is skipped'
run ''; check no "$code" "$out" 'no base at all is skipped'

exit "$FAILED"
