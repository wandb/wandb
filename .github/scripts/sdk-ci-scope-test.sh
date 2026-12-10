#!/usr/bin/env bash
set -euo pipefail

selector="$(cd "$(dirname "$0")" && pwd)/sdk-ci-scope.sh"
repo="$(mktemp -d)"
trap 'rm -rf "$repo"' EXIT
cd "$repo"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
git init --quiet --initial-branch=main
git config user.email sdk-ci@example.invalid
git config user.name sdk-ci

check_scope() {
  export GITHUB_OUTPUT="$repo/.git/scope"
  : > "$GITHUB_OUTPUT"
  GITHUB_EVENT_NAME="$1" bash "$selector"
  diff -u <(echo "run_sdk=$2") "$GITHUB_OUTPUT"
}

merge_change() {
  git switch --quiet -c change
  git add -A
  git commit --quiet -m change
  git switch --quiet main
  git merge --quiet --no-ff change -m merge
  git branch -D change >/dev/null
}

mkdir -p docs/sdk
touch source.py
git add -A
git commit --quiet -m initial
check_scope pull_request true  # Missing merge parent.

touch docs/sdk/guide.md docs/diagram.svg README.md
merge_change
check_scope pull_request false
check_scope push true
check_scope workflow_dispatch true

git mv source.py docs/renamed.md
merge_change
check_scope pull_request true

touch docs/notes.md package_readme.md
merge_change
check_scope pull_request true

touch $'docs/notes.md\ncode.py'
merge_change
check_scope pull_request true
