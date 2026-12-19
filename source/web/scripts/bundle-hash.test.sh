#!/usr/bin/env bash
# Tests scripts/bundle-hash.sh against fixture workspaces built in a temp
# directory: each refusal the guard makes on report/dist/ (an oversize page, a
# second file, a symlink, an external script, link or image, one behind a
# quoted >, between comment markers inside quoted values, after a script or
# style close tag ending in whitespace or /, or after a title holding <script
# or <!--, a src= inside a quoted value included, any HTML comment, a quote in
# a tag's attribute name, a close tag carrying attributes, a raw-text element
# such as xmp or plaintext, a <base href>, and a page perl could not scan) in
# every mode that computes the dist
# digest, clean pages that pass them all, --write refusing a symlinked
# bundle.sha256 or one that is a directory, a missing or differing embedded copy
# failing --check, and a tsconfig.json edit moving the inputs digest. It needs
# bash, git and perl, and no network.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
failures=0

# Each fixture keeps its embedded copy beside its own bundle; the path is
# relative to the workspace, as the guard resolves it.
export BUNDLE_EMBED=embed/index.html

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

root="$(fixture comment-script)"
printf '<!-- a <script tag in a comment --><img src="https://example.com/x.png"><script>var a=1;</script>\n' >"$root/report/dist/index.html"
modes "an external image after a comment holding <script" fail "$root" "references files or URLs"

root="$(fixture comment-in-quotes)"
printf '<div title="<!--"></div><img src="https://example.com/x.png"><div title="-->"></div>\n' >"$root/report/dist/index.html"
modes "an external image between quoted comment markers" fail "$root" "references files or URLs"

root="$(fixture comment-with-img)"
printf '%s\n' '<!-- <img src="https://example.com/x.png"> --><p>page</p>' >"$root/report/dist/index.html"
modes "an HTML comment holding an external image" fail "$root" "refuses comments"

root="$(fixture comment-abrupt)"
printf '%s\n' '<!--><img src="https://example.com/x.png"><!-- -->' >"$root/report/dist/index.html"
modes "an external image after an abruptly closed <!-->" fail "$root" "refuses comments"

root="$(fixture comment-abrupt-dash)"
printf '%s\n' '<!---><img src="https://example.com/x.png"><!-- -->' >"$root/report/dist/index.html"
modes "an external image after an abruptly closed <!--->" fail "$root" "refuses comments"

root="$(fixture comment-bang)"
printf '%s\n' '<!-- a --!><img src="https://example.com/x.png"><!-- -->' >"$root/report/dist/index.html"
modes "an external image after a comment closed by --!>" fail "$root" "refuses comments"

root="$(fixture script-close-space)"
printf '%s\n' '<script>1</script ><img src="https://example.com/x"><script>2</script>' >"$root/report/dist/index.html"
modes "an external image after </script >" fail "$root" "references files or URLs"

root="$(fixture script-close-slash)"
printf '%s\n' '<script>1</script/><img src="https://example.com/x"><script>2</script>' >"$root/report/dist/index.html"
modes "an external image after </script/>" fail "$root" "references files or URLs"

root="$(fixture script-close-newline)"
printf '%s\n' $'<script>1</script\n><img src="https://example.com/x"><script>2</script>' >"$root/report/dist/index.html"
modes "an external image after a </script closed on the next line" fail "$root" "references files or URLs"

root="$(fixture style-close-space)"
printf '%s\n' '<style>a{}</style ><img src="https://example.com/x.png"><style>b{}</style>' >"$root/report/dist/index.html"
modes "an external image after </style >" fail "$root" "references files or URLs"

root="$(fixture title-script)"
printf '%s\n' '<title><script></title><img src="https://example.com/x.png"></script>' >"$root/report/dist/index.html"
modes "an external image after a title holding <script" fail "$root" "references files or URLs"

root="$(fixture title-comment)"
printf '%s\n' '<title><!--</title><img src="https://example.com/t.png"><p>--></p>' >"$root/report/dist/index.html"
modes "an external image after a title holding <!--" fail "$root" "references files or URLs"

root="$(fixture title-pass '<title>lydite</title><img src="data:image/png;base64,AA">')"
modes "a title beside a data: image" pass "$root"

root="$(fixture title-stray-quote)"
printf '%s\n' "<title x'>t</title><img src=\"https://e.x/x.png\"><script src=\"https://e.x/a.js\"></script><!-- c --><b y'>z</title>" >"$root/report/dist/index.html"
modes "a quote in a title's attribute name" fail "$root" "cannot read"

root="$(fixture img-stray-quote)"
printf '%s\n' "<img x'><script src=\"https://e.x/a.js\"></script>'>" >"$root/report/dist/index.html"
modes "a quote in an image's attribute name" fail "$root" "cannot read"

root="$(fixture name-opens-with-equals)"
printf '%s\n' '<script ="a></script>"><img src="https://example.com/x"></script>' >"$root/report/dist/index.html"
modes "a script attribute name opening with = and a quote" fail "$root" "cannot read"

root="$(fixture textarea-unquoted-quote)"
printf '%s\n' "<textarea a=b'c>x</textarea><img src=\"https://example.com/x.png\"><b title='>y</textarea>" >"$root/report/dist/index.html"
modes "an external image after a textarea whose unquoted value holds a quote" fail "$root" "references files or URLs"

root="$(fixture unquoted-quote-src)"
printf '%s\n' "<img x=b'c= src=https://example.com/x y=z'>" >"$root/report/dist/index.html"
modes "an external src after an unquoted value holding a quote" fail "$root" "references files or URLs"

root="$(fixture vertical-tab-name)"
printf '%s\n' $'<script\vx><img src="https://example.com/x"></script>' >"$root/report/dist/index.html"
modes "an external image inside an element whose name runs past script through a vertical tab" fail "$root" "references files or URLs"

root="$(fixture custom-script-element)"
printf '%s\n' '<script-x><img src="https://example.com/x"></script>' >"$root/report/dist/index.html"
modes "an external image inside a custom element named script-x" fail "$root" "references files or URLs"

root="$(fixture close-stray-quote)"
printf '%s\n' "<script>1</script x'><img src=\"https://example.com/x\"><script>2</script>" >"$root/report/dist/index.html"
modes "a close tag with a quote in an attribute name" fail "$root" "cannot read"

for el in script style title textarea; do
  root="$(fixture "$el-close-attrs")"
  printf '%s\n' "<$el>1</$el a=\"><$el>\"><img src=\"https://example.com/x\"></$el>" >"$root/report/dist/index.html"
  modes "an external image after a $el close tag holding a quoted >" fail "$root" "end tag carrying attributes"
done

for el in xmp iframe noembed noframes noscript plaintext; do
  root="$(fixture "raw-$el")"
  printf '%s\n' "<$el><script></$el><img src=\"https://example.com/x\"></script>" >"$root/report/dist/index.html"
  modes "an external image after a <script> inside $el" fail "$root" "raw-text element"
done

root="$(fixture plaintext-alone)"
printf '%s\n' '<p>page</p><plaintext>' >"$root/report/dist/index.html"
modes "a plaintext element" fail "$root" "raw-text element"

root="$(fixture base)"
printf '<base href="https://example.com/"><img src="#x">\n' >"$root/report/dist/index.html"
modes "a <base href> beside an in-page reference" fail "$root" "references files or URLs"

root="$(fixture src-in-title '<img title="Width > height, src=illustration" src="data:image/png;base64,AA">')"
modes "a title mentioning src= before a data: src" pass "$root"

root="$(fixture data-in-title)"
printf '<img title='"'"'x src="data:x"'"'"' src="https://example.com/x.png">\n' >"$root/report/dist/index.html"
modes "an external image after a title holding src=\"data:\"" fail "$root" "references files or URLs"

root="$(fixture symlinked-record)"
printf 'outside\n' >"$tmp/record-target"
rm "$root/bundle.sha256"
ln -s "$tmp/record-target" "$root/bundle.sha256"
expect "a symlinked bundle.sha256: --write" fail "$root" "symlink" --write
if [ "$(cat "$tmp/record-target")" != outside ]; then
  echo "FAIL a symlinked bundle.sha256: --write changed the link's target"
  failures=$((failures + 1))
else
  echo "ok   a symlinked bundle.sha256: the link's target is unchanged"
fi

root="$(fixture directory-record)"
rm "$root/bundle.sha256"
mkdir "$root/bundle.sha256"
expect "a bundle.sha256 that is a directory: --write" fail "$root" "could not replace" --write
if [ -n "$(ls -A "$root/bundle.sha256")" ]; then
  echo "FAIL a bundle.sha256 that is a directory: --write wrote into it"
  failures=$((failures + 1))
else
  echo "ok   a bundle.sha256 that is a directory: nothing written into it"
fi

root="$(fixture write-temp)"
expect "a regular bundle.sha256: --write" pass "$root" "" --write
leftover="$(find "$root" -maxdepth 1 -name '.bundle.sha256.*')"
if [ -n "$leftover" ] || [ -L "$root/bundle.sha256" ] || [ ! -f "$root/bundle.sha256" ]; then
  echo "FAIL a regular bundle.sha256: --write left $leftover or no regular file"
  failures=$((failures + 1))
else
  echo "ok   a regular bundle.sha256: --write leaves one regular file and no temp file"
fi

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

root="$(fixture embed-missing)"
rm "$root/embed/index.html"
expect "a missing embedded copy: --check" fail "$root" "embedded copy embed/index.html is missing" --check
expect "a missing embedded copy: --write" pass "$root" "" --write
expect "a missing embedded copy: --check after --write" pass "$root" "" --check

root="$(fixture embed-differs)"
printf '<p>stale</p>\n' >"$root/embed/index.html"
expect "a differing embedded copy: --check" fail "$root" "differs from" --check
expect "a differing embedded copy: --check-against" fail "$root" "differs from" --check-against HEAD
expect "a differing embedded copy: --write" pass "$root" "" --write
expect "a differing embedded copy: --check after --write" pass "$root" "" --check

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
