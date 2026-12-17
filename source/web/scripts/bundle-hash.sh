#!/usr/bin/env bash
# Ties the committed dashboard bundle to what it is built from, so a change to
# the dashboard that was never rebuilt fails CI instead of shipping the previous
# bundle silently, and a bundle edited without re-recording its digest fails it
# too (ADR 0010, "The dashboard bundle is committed, and guarded").
#
# bundle.sha256 records two digests, one per line, each "<name> <hex>":
#
#   inputs <hex>   over the workspace's pnpm-workspace.yaml, root package.json
#                  and pnpm-lock.yaml, and, for every package in the workspace,
#                  its package.json, tsconfig.json, tsconfig.build.json,
#                  src/**, index.html and vite.config.ts where present
#   dist <hex>     over report/dist/index.html, the bytes that ship
#
# --write, --check and --check-against each refuse a report/dist/ unless it is a
# regular directory, index.html is a regular file and its only entry, it is at
# most 1 MiB, and it names no other file or URL through a <script src>, <link
# href> or <img src> (a data: URI or an in-page # reference is fine, and so is
# anything inside an inline script or style body or title or textarea text,
# each ending at its first close tag of the same name followed by whitespace, /
# or >; a quoted attribute value holding a > does not end the tag, and text
# inside a quoted value is never read as an attribute). It refuses any HTML
# comment outside those bodies and quoted attribute values, rather than parse
# where the comment ends, and likewise any xmp, iframe, noembed, noframes,
# noscript or plaintext element, any end tag carrying attributes, and any tag
# it cannot read the way HTML does (a quote in an attribute name, an
# unterminated quoted value). It also refuses any <base href>, whatever its
# target, because a base redirects every in-page and relative reference on the
# page, the # and data: ones the guard otherwise lets through included. The
# dist digest is taken over that one inspected file, so it covers exactly the
# bytes the checks read, and the Go binary embeds it. The guard does not read
# CSS url() or @import, style attributes, or the src or srcset of any other
# element, so the reviewer owns those in the dist/ diff.
#
# The Go binary embeds a committed copy of report/dist/index.html, at
# ../cli/internal/reportbundle/index.html relative to source/web unless
# BUNDLE_EMBED names another path relative to source/web. --write copies the
# bundle there, and --check and --check-against fail when that copy is missing
# or differs from report/dist/index.html, so the bytes the binary embeds are the
# bytes recorded.
#
# --write refuses a bundle.sha256 that is a symlink, and replaces the file
# with a rename(2) of a temp file rather than writing into it, so it never
# writes through a link to a file outside source/web, and a link swapped in
# after the check is itself replaced rather than followed into a directory.
#
# The workspace's packages are the ones pnpm-workspace.yaml's `packages:` globs
# name, never a list kept here: a package added under a workspace glob is an
# input the moment it holds a package.json, so a library the Report renders
# through cannot change without moving the inputs digest. The globs are read
# from the file itself and pnpm is never run, so no mode executes code the
# repository configures; a glob form the guard does not read fails the run
# rather than hashing a partial workspace.
#
# Each digest is computed the same way: every file is hashed on its own, the
# "<digest>  <path>" lines are sorted bytewise with paths relative to
# source/web, and that listing is hashed again — so a digest depends on file
# contents and names only, never on where the checkout lives, on a locale's
# collation, or on whether the host ships sha256sum (Linux) or shasum (macOS).
#
# --check fails when either recomputed digest differs from its recorded one: an
# input changed without a rebuild and re-record, or dist/ changed without a
# re-record. Neither needs Node, and neither depends on Vite producing
# byte-identical output across machines — nothing here rebuilds the bundle.
#
# --check alone cannot catch a dist/ edited by hand and re-recorded, because the
# re-record makes the file agree with itself. --check-against <ref> narrows that:
# it reads bundle.sha256 as recorded at <ref> and fails when the recorded dist
# digest moved while the recorded inputs digest did not, so a bundle that changed
# while nothing it is built from did is rejected. It does not verify dist/ when
# the inputs digest moved too: a hand edit to dist/ alongside any input change
# (a comment in any package's src/, a lockfile bump), re-recorded with --write,
# passes. Only a
# rebuild could show that dist/ is what the inputs produce, which ADR 0010 rules
# out, so whenever dist/ moves its diff is the reviewer's to own. When
# <ref> records no dist digest — no bundle.sha256 there yet, or one recording
# the inputs digest alone — there is nothing to compare against, and the
# comparison is skipped with a message saying so.
#
# Usage:
#   scripts/bundle-hash.sh                       print both current digests
#   scripts/bundle-hash.sh --write               record them in bundle.sha256 and
#                                                copy the bundle to the embed path
#   scripts/bundle-hash.sh --check               fail unless bundle.sha256 matches them
#   scripts/bundle-hash.sh --check-against REF   --check, then fail if dist moved
#                                                while inputs did not since REF
set -euo pipefail
export LC_ALL=C

web="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$web"

recorded=bundle.sha256
workspace_inputs=(pnpm-workspace.yaml package.json pnpm-lock.yaml)
package_inputs=(package.json tsconfig.json tsconfig.build.json index.html vite.config.ts)
max_bytes=1048576
dist=report/dist
embed="${BUNDLE_EMBED:-../cli/internal/reportbundle/index.html}"
rebuild="  cd source/web && pnpm install --frozen-lockfile && pnpm -r build && scripts/bundle-hash.sh --write  # also copies the bundle to $embed"

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 | cut -d' ' -f1; }
else
  echo "bundle-hash: neither sha256sum nor shasum is on PATH" >&2
  exit 2
fi
if [ -f "$dist/index.html" ] && ! command -v perl >/dev/null 2>&1; then
  echo "bundle-hash: perl is not on PATH, and it reads source/web/$dist/index.html for external references" >&2
  exit 2
fi

# digest reads NUL-separated paths on stdin and prints the hash of their sorted
# "<digest>  <path>" listing. A path named twice is hashed once.
digest() {
  local f
  sort -zu | while IFS= read -r -d '' f; do
    printf '%s  %s\n' "$(sha256 <"$f")" "$f"
  done | sha256
}

# packages prints every workspace package's directory relative to source/web,
# one per line, with the workspace root as ".". The set is read from the
# `packages:` globs in pnpm-workspace.yaml and a directory counts only when it
# holds a package.json, which is pnpm's own rule. Nothing here runs pnpm, so the
# guard executes no code the repository configures. A glob form this does not
# read (a negation, a `**`, a `*` anywhere but a whole trailing segment) fails
# the run rather than hashing a partial workspace.
packages() {
  local pattern base d
  echo .
  while IFS= read -r pattern; do
    [ -n "$pattern" ] || continue
    case "$pattern" in
      /* | *..* | '!'* | *'**'* | *'?'* | *'['*)
        echo "bundle-hash: pnpm-workspace.yaml lists \"$pattern\", a form this guard does not read" >&2
        return 2
        ;;
      */\*)
        base="${pattern%/\*}"
        case "$base" in *'*'*)
          echo "bundle-hash: pnpm-workspace.yaml lists \"$pattern\", a form this guard does not read" >&2
          return 2
          ;;
        esac
        for d in "$base"/*/; do
          d="${d%/}"
          if [ -f "$d/package.json" ]; then echo "$d"; fi
        done
        ;;
      *'*'*)
        echo "bundle-hash: pnpm-workspace.yaml lists \"$pattern\", a form this guard does not read" >&2
        return 2
        ;;
      *)
        if [ -f "$pattern/package.json" ]; then echo "${pattern%/}"; fi
        ;;
    esac
  done < <(awk '
    /^packages:/ {
      rest = $0
      sub(/^packages:[[:space:]]*/, "", rest)
      sub(/[[:space:]]*#.*$/, "", rest)
      if (rest != "") { print rest; next }
      in_list = 1
      next
    }
    in_list && /^[^[:space:]-]/ { in_list = 0 }
    in_list && /^[[:space:]]*-[[:space:]]+/ {
      sub(/^[[:space:]]*-[[:space:]]+/, "")
      sub(/[[:space:]]+#.*$/, "")
      gsub(/^["\x27]|["\x27]$/, "")
      print
    }
  ' pnpm-workspace.yaml)
}

compute_inputs() {
  local f pkg prefix list
  for f in "${workspace_inputs[@]}"; do
    if [ ! -f "$f" ]; then
      echo "bundle-hash: source/web/$f is missing, and it is one of the bundle's inputs" >&2
      return 2
    fi
  done
  list="$(packages)" || return 2
  {
    for f in "${workspace_inputs[@]}"; do printf '%s\0' "$f"; done
    while IFS= read -r pkg; do
      if [ "$pkg" = . ]; then prefix=""; else prefix="$pkg/"; fi
      for f in "${package_inputs[@]}"; do
        if [ -f "$prefix$f" ]; then printf '%s\0' "$prefix$f"; fi
      done
      if [ -d "${prefix}src" ]; then find "${prefix}src" -type f -print0; fi
    done <<<"$list"
  } | digest
}

# external_refs prints every <script src>, <link href> and <img src> in the
# HTML file $1 whose target is neither a data: URI nor an in-page # reference,
# every <base href> whatever its target, and a refusal line for each kind of
# markup it refuses rather than parse. Inline script and style bodies and title
# and textarea text are dropped first, in one left-to-right pass that also
# consumes every other tag whole and keeps it, open tags of those four
# included, so whichever of them opens earliest consumes its whole extent: a
# bundled library's own markup strings are not read as the page's, and a "<!--"
# inside one of those bodies or a quoted attribute value is not a comment. A
# body ends at the first close tag of its own name followed by whitespace, / or
# >, as HTML ends it; when that close tag cannot be read, the body is not
# dropped at all. What the pass refuses:
#   - any other "<!--": how far a comment reaches turns on closers ("<!-->",
#     "--!>") a regex reads differently from a browser;
#   - xmp, iframe, noembed, noframes, noscript and plaintext, whose content a
#     browser reads as text, so a "<script>" inside one opens no body there;
#   - an end tag carrying attributes, which no bundler emits;
#   - a "<" and a letter, or "</" and a letter, that no tag reading consumes:
#     a quote in an attribute name or an unterminated quoted value, where the
#     tag's extent is a guess. Leaving one unconsumed would let the scan below
#     skip it silently.
# A tag's attributes are read as HTML tokenizes them: a quote opens a value
# only after a name and =, an = before any name starts a name, and the reading
# is possessive, so no backtracked reading stands in for the HTML one when the
# HTML one fails. So title="a>b" does not hide the src after it, and a quote
# inside an unquoted value opens nothing. Each tag's attributes are then read
# one name=value pair at a time by the same rules, so text inside a quoted
# value is never taken for an attribute. Only the first attribute of the wanted
# name counts, as HTML ignores a duplicate. Whitespace is HTML's: tab, newline,
# form feed, carriage return and space. Nothing else is read: CSS url() and
# @import, style attributes and other elements' src or srcset pass.
external_refs() {
  perl -0777 -ne '
    my $ws = qr{[\t\n\f\r ]};
    my $attr_list = qr{(?:[\t\n\f\r /]++|[^\t\n\f\r />"\x27][^\t\n\f\r />="\x27]*+(?:$ws*+=$ws*+(?:"[^"]*+"|\x27[^\x27]*+\x27|[^\t\n\f\r >"\x27][^\t\n\f\r >]*+)?)?)*+};
    my $name_end = qr{(?=[\t\n\f\r />])};
    my $end = qr{$name_end$attr_list>};
    my ($comment, $raw, $end_attrs, $unread);
    s{(<(script|style|title|textarea)$name_end$attr_list>)(?:(?!</\g2$name_end).)*+(</\g2$end)|(<!--)|(<(?:xmp|iframe|noembed|noframes|noscript|plaintext)$name_end)|(</?[A-Za-z][^\t\n\f\r />]*+$attr_list>)|(</?[A-Za-z])}{
      my ($open, $close, $tag) = ($1, $3 // $6, $6);
      $comment = 1 if defined $4;
      $raw = 1 if defined $5;
      $unread = 1 if defined $7;
      $end_attrs = 1 if defined $close && $close =~ m{^</[A-Za-z][^\t\n\f\r />]*+[\t\n\f\r /]+[^\t\n\f\r />]};
      $open // $tag // ""
    }gise;
    print "an HTML comment: the guard refuses comments rather than parse them\n" if $comment;
    print "a raw-text element (xmp, iframe, noembed, noframes, noscript, plaintext): the guard refuses them rather than parse them\n" if $raw;
    print "an end tag carrying attributes: the guard refuses them rather than parse them\n" if $end_attrs;
    print "markup the guard cannot read (a quote in an attribute name, or an unterminated quoted value): the guard refuses it rather than guess where the tag ends\n" if $unread;
    while (/<(script|link|img|base)\b($attr_list)>/gis) {
      my ($tag, $attrs) = ($1, $2);
      my $name = lc($tag) =~ /^(?:link|base)$/ ? "href" : "src";
      my ($found, $target);
      while ((pos($attrs) // 0) < length $attrs) {
        if ($attrs =~ /\G[\t\n\f\r \/]*([^\t\n\f\r \/>"\x27][^\t\n\f\r \/>="\x27]*)(?:[\t\n\f\r ]*=[\t\n\f\r ]*(?:"([^"]*)"|\x27([^\x27]*)\x27|([^\t\n\f\r >]*)))?/gc) {
          next if $found || lc($1) ne $name;
          $found = 1;
          $target = defined $2 ? $2 : defined $3 ? $3 : $4;
        } else {
          $attrs =~ /\G[\s\S]/gc;
        }
      }
      next unless defined $target;
      next if lc($tag) ne "base" && $target =~ /^\s*(?:data:|#)/i;
      print "<$tag $name=\"$target\">\n";
    }
  ' "$1"
}

compute_dist() {
  local size extra refs
  if [ -L "$dist" ] || [ -L "$dist/index.html" ]; then
    echo "bundle-hash: source/web/$dist/index.html is reached through a symlink; the bundle must be a regular file in a regular directory" >&2
    return 1
  fi
  if [ ! -f "$dist/index.html" ]; then
    echo "bundle-hash: source/web/$dist/index.html is missing, so there is no committed bundle to embed; rebuild it:" >&2
    echo "$rebuild" >&2
    return 1
  fi
  extra="$(find "$dist" -mindepth 1 ! -path "$dist/index.html")"
  if [ -n "$extra" ]; then
    echo "bundle-hash: source/web/$dist holds more than index.html; the bundle is the single index.html:" >&2
    echo "$extra" >&2
    return 1
  fi
  size="$(wc -c <"$dist/index.html" | tr -d ' ')"
  if [ "$size" -gt "$max_bytes" ]; then
    echo "bundle-hash: source/web/$dist/index.html is $size bytes, over the $max_bytes byte (1 MiB) limit" >&2
    return 1
  fi
  refs="$(external_refs "$dist/index.html")" || {
    echo "bundle-hash: could not scan source/web/$dist/index.html for external references (is perl on PATH?)" >&2
    return 2
  }
  if [ -n "$refs" ]; then
    echo "bundle-hash: source/web/$dist/index.html references files or URLs outside itself, or holds markup the guard refuses:" >&2
    echo "$refs" >&2
    return 1
  fi
  printf '%s\0' "$dist/index.html" | digest
}

# field prints the hex recorded under name in the bundle.sha256 text on stdin,
# or nothing when that text records no such line.
field() {
  awk -v name="$1" '$1 == name && NF == 2 { print $2; exit }'
}

check() {
  local inputs_now dist_now inputs_want dist_want failed=0
  if [ ! -f "$recorded" ]; then
    echo "bundle-hash: source/web/$recorded is missing; build the bundle and record its digests:" >&2
    echo "$rebuild" >&2
    return 1
  fi
  inputs_now="$(compute_inputs)"
  dist_now="$(compute_dist)"
  inputs_want="$(field inputs <"$recorded")"
  dist_want="$(field dist <"$recorded")"
  if [ -z "$inputs_want" ] || [ -z "$dist_want" ]; then
    echo "bundle-hash: source/web/$recorded does not record both an \"inputs\" and a \"dist\" digest; rebuild and re-record:" >&2
    echo "$rebuild" >&2
    return 1
  fi
  if [ "$inputs_now" != "$inputs_want" ]; then
    echo "bundle-hash: the dashboard's inputs changed and the committed bundle was not rebuilt." >&2
    echo "  inputs recorded in source/web/$recorded: $inputs_want" >&2
    echo "  inputs computed from the current tree:   $inputs_now" >&2
    failed=1
  fi
  if [ "$dist_now" != "$dist_want" ]; then
    echo "bundle-hash: the committed bundle under source/web/$dist does not match the dist digest recorded for it." >&2
    echo "  dist recorded in source/web/$recorded: $dist_want" >&2
    echo "  dist computed from the current tree:   $dist_now" >&2
    echo "  $dist/ is build output: change it only by rebuilding, never by hand." >&2
    failed=1
  fi
  if [ ! -f "$embed" ]; then
    echo "bundle-hash: the embedded copy $embed is missing; the Go binary embeds it." >&2
    failed=1
  elif ! cmp -s "$dist/index.html" "$embed"; then
    echo "bundle-hash: the embedded copy $embed differs from source/web/$dist/index.html." >&2
    failed=1
  fi
  if [ "$failed" -ne 0 ]; then
    echo "Rebuild the bundle, record its digests, and commit $dist/, $recorded and the embedded copy $embed:" >&2
    echo "$rebuild" >&2
    return 1
  fi
  echo "bundle-hash: source/web/$recorded matches the current inputs ($inputs_now) and dist ($dist_now)"
}

check_against() {
  local ref="$1" path base base_inputs base_dist head_inputs head_dist
  if ! git rev-parse --verify --quiet "$ref^{commit}" >/dev/null; then
    echo "bundle-hash: $ref does not name a commit in this repository" >&2
    return 2
  fi
  check
  path="$(git rev-parse --show-prefix)$recorded"
  if ! git cat-file -e "$ref:$path" 2>/dev/null; then
    echo "bundle-hash: $ref has no $path, so the bundle is new there; nothing to compare against"
    return 0
  fi
  base="$(git show "$ref:$path")"
  base_inputs="$(field inputs <<<"$base")"
  base_dist="$(field dist <<<"$base")"
  if [ -z "$base_inputs" ] || [ -z "$base_dist" ]; then
    echo "bundle-hash: $path at $ref records no dist digest; nothing to compare the bundle against"
    return 0
  fi
  head_inputs="$(field inputs <"$recorded")"
  head_dist="$(field dist <"$recorded")"
  if [ "$head_dist" != "$base_dist" ] && [ "$head_inputs" = "$base_inputs" ]; then
    echo "bundle-hash: the committed bundle changed since $ref, and nothing it is built from did." >&2
    echo "  inputs, recorded identically at $ref and now: $head_inputs" >&2
    echo "  dist recorded at $ref: $base_dist" >&2
    echo "  dist recorded now:     $head_dist" >&2
    echo "A rebuild follows a change to the workspace's manifests or lockfile, or to a package's" >&2
    echo "package.json, tsconfig.json, tsconfig.build.json, src/**, index.html or vite.config.ts; a bundle that changed on its own" >&2
    echo "was not produced by a rebuild. Restore $dist/ and $recorded from $ref." >&2
    return 1
  fi
  echo "bundle-hash: the bundle has not changed without its inputs changing since $ref"
}

case "${1:-}" in
  "")
    inputs_now="$(compute_inputs)"
    dist_now="$(compute_dist)"
    printf 'inputs %s\ndist %s\n' "$inputs_now" "$dist_now"
    ;;
  --write)
    inputs_now="$(compute_inputs)"
    dist_now="$(compute_dist)"
    if [ -L "$recorded" ]; then
      echo "bundle-hash: source/web/$recorded is a symlink; --write replaces a regular file and never writes through a link" >&2
      exit 1
    fi
    if [ -L "$embed" ]; then
      echo "bundle-hash: $embed is a symlink; --write replaces a regular file and never writes through a link" >&2
      exit 1
    fi
    mkdir -p "$(dirname "$embed")"
    cp "$dist/index.html" "$embed"
    tmp_recorded="$(mktemp "$web/.bundle.sha256.XXXXXX")"
    trap 'rm -f "$tmp_recorded"' EXIT
    printf 'inputs %s\ndist %s\n' "$inputs_now" "$dist_now" >"$tmp_recorded"
    chmod 0644 "$tmp_recorded"
    perl -e 'rename $ARGV[0], $ARGV[1] or die "bundle-hash: could not replace $ARGV[1]: $!\n"' "$tmp_recorded" "$recorded"
    echo "bundle-hash: recorded inputs $inputs_now and dist $dist_now in source/web/$recorded"
    ;;
  --check)
    check
    ;;
  --check-against)
    if [ -z "${2:-}" ]; then
      echo "usage: scripts/bundle-hash.sh --check-against <git-ref>" >&2
      exit 2
    fi
    check_against "$2"
    ;;
  *)
    echo "usage: scripts/bundle-hash.sh [--write | --check | --check-against <git-ref>]" >&2
    exit 2
    ;;
esac
