#!/usr/bin/env bash
# Check the adopters table of ADOPTERS.md: three columns, an organization
# linked to an https site, contacts linked to GitHub or LinkedIn profiles,
# a non-empty usage, alphabetical order. Format only: no link is fetched.
#
#   scripts/check-adopters.sh              check ADOPTERS.md
#   scripts/check-adopters.sh other.md     check another file
#
# Errors use the GitHub Actions annotation format, readable locally too.
set -euo pipefail
# Byte order for the alphabetical check, the same on macOS and Linux.
export LC_ALL=C

file="${1:-$(dirname "$0")/../ADOPTERS.md}"
organization_link='^\[[^]]+\]\(https://[^[:space:]()]+\)$'
contact_link='^\[[^]]+\]\(https://(github\.com/[A-Za-z0-9-]+|(www\.)?linkedin\.com/in/[^[:space:]()/]+)/?\)$'

errors=0
fail() {
  echo "::error file=$file,line=$1::$2"
  errors=$((errors + 1))
}
trim() {
  local text="$1"
  text="${text#"${text%%[![:space:]]*}"}"
  printf '%s' "${text%"${text##*[![:space:]]}"}"
}

header=0
number=0
rows=0
previous=""
while IFS= read -r line || [ -n "$line" ]; do
  number=$((number + 1))
  line=$(trim "$line")
  if [ "$header" -eq 0 ]; then
    [ "$(printf '%s' "$line" | tr -d ' ')" = "|Organization|Contact|Usage|" ] && header=$number
    continue
  fi
  [ "$number" -eq $((header + 1)) ] && continue
  case "$line" in "|"*) ;; *) break ;; esac
  rows=$((rows + 1))

  body="${line#|}"
  IFS='|' read -r -a cells <<< "${body%|}"
  if [ "${#cells[@]}" -ne 3 ]; then
    fail "$number" "expected 3 columns, found ${#cells[@]}"
    continue
  fi
  organization=$(trim "${cells[0]}")
  usage=$(trim "${cells[2]}")
  [[ $organization =~ $organization_link ]] ||
    fail "$number" "Organization must be a markdown link to an https URL: [Name](https://...)"
  IFS=',' read -r -a contacts <<< "${cells[1]}"
  for contact in "${contacts[@]}"; do
    [[ $(trim "$contact") =~ $contact_link ]] ||
      fail "$number" "Contact must be markdown links to GitHub or LinkedIn profiles, separated by commas"
  done
  [ -n "$usage" ] || fail "$number" "Usage must not be empty"

  name=$(printf '%s' "$organization" | sed 's/^\[\([^]]*\)\].*/\1/' | tr '[:upper:]' '[:lower:]')
  if [ -n "$previous" ] && [[ ! $previous < $name ]]; then
    fail "$number" "entries must be in alphabetical order, without duplicates"
  fi
  previous=$name
done < "$file"

[ "$header" -ne 0 ] || fail 1 "table header must be: | Organization | Contact | Usage |"
[ "$header" -eq 0 ] || [ "$rows" -gt 0 ] || fail "$header" "the table has no entries"
[ "$errors" -eq 0 ]
