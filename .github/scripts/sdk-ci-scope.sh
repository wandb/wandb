#!/usr/bin/env bash
set -euo pipefail

only_docs() {
  local path saw_docs=false
  while IFS= read -r -d '' path; do
    case "$path" in
      docs/*.md|docs/*.svg|BREAKING.md|CHANGELOG.md|CHANGELOG.unreleased.md|CODE_OF_CONDUCT.md|CONTRIBUTING.md|README.md|SECURITY.md)
        saw_docs=true ;;
      *) return 1 ;;
    esac
  done
  [[ "$saw_docs" == true ]]
}

run_sdk=true
# pull_request checks out GitHub's test merge. Its first parent is the target.
# With rename detection off, moving code into docs still reports the deletion.
if [[ ${GITHUB_EVENT_NAME:-} == pull_request ]] &&
  git rev-parse --verify --quiet 'HEAD^2' >/dev/null &&
  git diff --name-only --no-renames -z HEAD^1 HEAD -- | only_docs; then
  run_sdk=false
fi
echo "run_sdk=$run_sdk" >> "$GITHUB_OUTPUT"
