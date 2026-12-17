#!/usr/bin/env bash
# Tests scripts/bundle-hash.sh against fixture workspaces built in a temp
# directory: each refusal the guard makes on report/dist/ (an oversize page, a
# second file, a symlink, an external script, link or image, one behind a
# quoted > included, and a page perl could not scan) in every mode that
# computes the dist digest, clean pages that pass them all, and a tsconfig.json
# edit moving the inputs digest. It needs bash, git and perl, and no network.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
failures=0

# fixture <name> [page] creates a one-package workspace with a bundle (a clean
# one unless page is given), a recorded digest and a git history, and prints
# its path.
fixture() {
  local root="$tmp/$1"
  local page="${2:-<!doctype html><html><body><script>var s=\"<img src=x>\";</script><img src=\"data:image/png;base64,AA\"><a href=\"#top\">top</a></body></html>}"
  mkdir -p "$root/scripts" "$root/report/src" "$root/report/dist"
  cp "$here/bundle-hash.sh" "$root/scripts/"
  printf 'packages:\n  - report\n' >"$root/pnpm-workspace.yaml"
  printf '{"name":"fixture"}\n' >"$root/package.json"
  printf 'lockfileVersion: 1\n' >"$root/pnpm-lock.yaml"
  printf '{"name":"report"}\n' >"$root/report/package.json"
  printf 'export {}\n' >"$root/report/src/main.ts"
  printf '%s\n' "$page" >"$root/report/dist/index.html"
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

root="$(fixture quoted-pass '<script title="a>b">var s="<img src=x>";</script><img title="a>b" src="data:image/png;base64,AA">')"
modes "a quoted > beside inline and data: references" pass "$root"

root="$(fixture quoted-img)"
printf '<img title="a>b" src="https://example.com/x.png">\n' >"$root/report/dist/index.html"
modes "an external image after a quoted >" fail "$root" "references files or URLs"

root="$(fixture quoted-script)"
printf '<script title="a>b" src="https://example.com/x.js"></script>\n' >"$root/report/dist/index.html"
modes "an external script after a quoted >" fail "$root" "references files or URLs"

root="$(fixture quoted-link)"
printf "<link title='a>b' href=\"https://example.com/x.css\">\n" >"$root/report/dist/index.html"
modes "an external link after a quoted >" fail "$root" "references files or URLs"

root="$(fixture symlinked-page)"
mv "$root/report/dist/index.html" "$root/page.html"
ln -s ../../page.html "$root/report/dist/index.html"
modes "a symlinked index.html" fail "$root" "symlink"

root="$(fixture symlinked-dist)"
mv "$root/report/dist" "$root/real-dist"
ln -s ../real-dist "$root/report/dist"
modes "a symlinked dist" fail "$root" "symlink"

# A perl that runs and fails must refuse the bundle rather than read as one
# naming no external reference, and --write must record nothing.
root="$(fixture no-perl)"
mkdir "$root/stub"
printf '#!/bin/sh\nexit 1\n' >"$root/stub/perl"
chmod +x "$root/stub/perl"
before="$(cat "$root/bundle.sha256")"
printf '<p>rebuilt</p>\n' >"$root/report/dist/index.html"
PATH="$root/stub:$PATH" modes "a page perl could not scan" fail "$root" "could not scan"
if [ "$(cat "$root/bundle.sha256")" != "$before" ]; then
  echo "FAIL a page perl could not scan: --write recorded bundle.sha256"
  failures=$((failures + 1))
else
  echo "ok   a page perl could not scan: nothing recorded"
fi

root="$(fixture tsconfig)"
(
  cd "$root"
  printf '{}\n' >report/tsconfig.json
  scripts/bundle-hash.sh --write >/dev/null
  printf '{"compilerOptions":{"strict":true}}\n' >report/tsconfig.json
)
expect "a tsconfig.json edit: --check before --write" fail "$root" "inputs changed" --check
expect "a tsconfig.json edit: --write" pass "$root" "" --write
expect "a tsconfig.json edit: --check after --write" pass "$root" "" --check

if [ "$failures" -ne 0 ]; then
  echo "$failures failed" >&2
  exit 1
fi
echo "all passed"
