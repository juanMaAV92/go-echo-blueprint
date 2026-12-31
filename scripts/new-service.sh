#!/usr/bin/env bash
# Creates a new service from the files that git tracks here, with its own name and module.
# It works with the BSD tools of macOS (bash 3.2) and with the GNU ones. It needs Go.
#
#   scripts/new-service.sh <name> <module> <destination>
#   scripts/new-service.sh billing-api github.com/acme/billing-api ../billing-api
set -euo pipefail
export LC_ALL=C

die() {
  echo "new-service: $1" >&2
  exit 1
}

[ "$#" -eq 3 ] || die "usage: scripts/new-service.sh <name> <module> <destination>"
name=$1
module=$2
destination=${3%/}

# The name goes into the logs, the traces, Docker and the local database.
[[ $name =~ ^[a-z][a-z0-9]*(-[a-z0-9]+)*$ ]] && [ "${#name}" -le 50 ] ||
  die "invalid name '$name': use lowercase letters, digits and single hyphens, starting with a letter, 50 at most (billing-api)"

[[ $module =~ ^[a-zA-Z0-9][a-zA-Z0-9._~-]*(/[a-zA-Z0-9][a-zA-Z0-9._~-]*)*$ ]] ||
  die "invalid module '$module': use a path such as github.com/acme/billing-api"
old_module=github.com/juanMaAV92/go-blueprint
case $module in
  "$old_module" | "$old_module"/* | github.com/juanMaAV92/go-utils | github.com/juanMaAV92/go-utils/*)
    die "invalid module '$module': it is taken by the blueprint or by go-utils"
    ;;
esac
# A single word could be a package of Go itself (net/http), and its imports would change meaning.
[[ ${module%%/*} == *.* || $module == */* ]] || die "invalid module '$module': use two segments or more, such as acme/billing-api"
if [[ ${module%%/*} != *.* ]] && [ -d "$(go env GOROOT)/src/${module%%/*}" ]; then
  die "invalid module '$module': '${module%%/*}' belongs to Go"
fi

[ -n "$destination" ] || die "the destination is empty"
if [ -e "$destination" ] || [ -L "$destination" ]; then
  die "the destination already exists: $destination"
fi

root=$(cd "$(dirname "$0")/.." && pwd)
git -C "$root" rev-parse --is-inside-work-tree >/dev/null 2>&1 || die "$root is not a git repository: it says which files to copy"

# Everything is built aside and moved at the end: a failure leaves nothing half made.
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
project=$work/project

# The old names become marks first, so that a new name that has an old one is not changed twice.
cat >"$work/rename.sed" <<SED
s#github\\.com/juanMaAV92/go-blueprint#@@MODULE@@#g
s/go-blueprint/@@NAME@@/g
s/Go Blueprint/@@NAME@@/g
s/goblueprint/@@NAME@@/g
s/blueprint/@@NAME@@/g
s#@@MODULE@@#$module#g
s/@@NAME@@/$name/g
SED

git -C "$root" ls-files -z >"$work/files"
while IFS= read -r -d '' file; do
  case $file in
    # The generator stays here. The license is the blueprint's: the new service chooses its own.
    scripts/new-service.sh | LICENSE) continue ;;
  esac
  [ -e "$root/$file" ] || die "$file is in git but not in the directory: commit its removal first"
  target=$project/$file
  mkdir -p "$(dirname "$target")"
  cp -p "$root/$file" "$target" # -p keeps the scripts executable

  # First what only makes sense in the blueprint goes out, then the lines for a service come in.
  sed -e '/^ *<!-- blueprint:start -->$/,/^ *<!-- blueprint:end -->$/d' \
    -e '/^ *# blueprint:start$/,/^ *# blueprint:end$/d' \
    -e 's/^<!-- service: \(.*\) -->$/\1/' \
    "$target" >"$work/content"
  sed -f "$work/rename.sed" "$work/content" >"$target"
done <"$work/files"

gofmt -w "$project" # the new module may change the order of the imports

mkdir -p "$(dirname "$destination")"
mv "$project" "$destination"
echo "Created $name ($module) in $destination"
echo "It starts with the users example. Next: cd $destination && git init && scripts/test-db.sh go test ./..."
