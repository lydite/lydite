#!/usr/bin/env bash
# Tests scripts/bundle-hash.sh against fixture workspaces built in a temp
# directory: each refusal the guard makes on report/dist/ (an oversize page, a
# second file, an external script, link or image) in every mode that computes
# the dist digest, and a clean page that passes them all. It needs bash, git
# and perl, and no network.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
failures=0

# fixture <name> creates a one-package workspace with a clean bundle, a
# recorded digest and a git history, and prints its path.
fixture() {
  local root="$tmp/$1"
  mkdir -p "$root/scripts" "$root/report/src" "$root/report/dist"
  cp "$here/bundle-hash.sh" "$root/scripts/"
  printf 'packages:\n  - report\n' >"$root/pnpm-workspace.yaml"
  printf '{"name":"fixture"}\n' >"$root/package.json"
  printf 'lockfileVersion: 1\n' >"$root/pnpm-lock.yaml"
  printf '{"name":"report"}\n' >"$root/report/package.json"
  printf 'export {}\n' >"$root/report/src/main.ts"
  printf '<!doctype html><html><body><script>var s="<img src=x>";</script><img src="data:image/png;base64,AA"><a href="#top">top</a></body></html>\n' >"$root/report/dist/index.html"
  (
    cd "$root"
    scripts/bundle-hash.sh --write >/dev/null
    git init -q .
    git add -A
    git -c user.name=t -c user.email=t@t commit -q -m base
  )
  echo "$root"
}

# expect <label> <want> <dir> <needle> <args...> runs the guard in dir. A
# refusal must also name the needle on stderr, so a failure the bad bundle did
# not cause (a stale recorded digest) cannot stand in for the refusal.
expect() {
  local label="$1" want="$2" dir="$3" needle="$4" got=pass out
  shift 4
  out="$(cd "$dir" && scripts/bundle-hash.sh "$@" 2>&1)" || got=fail
  if [ "$got" = "$want" ] && { [ "$want" = pass ] || grep -q -- "$needle" <<<"$out"; }; then
    echo "ok   $label"
  else
    echo "FAIL $label: wanted $want ($needle), got $got: $out"
    failures=$((failures + 1))
  fi
}

modes() {
  local label="$1" want="$2" dir="$3" needle="${4:-}"
  expect "$label: --write" "$want" "$dir" "$needle" --write
  expect "$label: --check" "$want" "$dir" "$needle" --check
  expect "$label: --check-against" "$want" "$dir" "$needle" --check-against HEAD
}

root="$(fixture clean)"
modes "a clean page" pass "$root"

root="$(fixture oversize)"
head -c 1048577 /dev/zero | tr '\0' 'a' >"$root/report/dist/index.html"
modes "a page over 1 MiB" fail "$root" "over the"

root="$(fixture exact)"
head -c 1048576 /dev/zero | tr '\0' 'a' >"$root/report/dist/index.html"
expect "a page of exactly 1 MiB: --write" pass "$root" "" --write

root="$(fixture extra)"
mkdir "$root/report/dist/assets"
echo x >"$root/report/dist/assets/app.js"
modes "a second file in dist" fail "$root" "holds more than index.html"

root="$(fixture script)"
printf '<script type="module" src="/assets/app.js"></script>\n' >"$root/report/dist/index.html"
modes "an external script" fail "$root" "references files or URLs"

root="$(fixture link)"
printf '<link rel="stylesheet" href="https://example.com/a.css">\n' >"$root/report/dist/index.html"
modes "an external link" fail "$root" "references files or URLs"

root="$(fixture img)"
printf "<img alt='' src='logo.png'>\n" >"$root/report/dist/index.html"
modes "an external image" fail "$root" "references files or URLs"

if [ "$failures" -ne 0 ]; then
  echo "$failures failed" >&2
  exit 1
fi
echo "all passed"
