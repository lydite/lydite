# Design tokens

The reasoning behind the design, the grammar of the CLI's output and the logo rules. The values — colours,
type, spacing, radius, elevation and motion — are in [DESIGN.md](../../DESIGN.md), which is the authority for
them, and a token named here is one of its. `docs/design/reference/design-system.dc.html` carries component
states neither file can.

Two conventions run through everything:

- **Severity is never carried by colour alone.** A glyph or a label always says it
  too. The CLI's `--no-color` drops colour and keeps every glyph for this reason, and
  the same rule binds the dashboard's pills and the PR comment's lists.
- **Status fills are the status colour at 14% alpha, with text and glyph at full
  strength.**

## Brand

Every violet here is sampled from the gem in the mark, so the interface and the
logo cannot drift apart. The greys are the stone's.

**The accent is one value per background, not one value.** No violet clears 4.5:1
on both white and a dark canvas — `primary-on-light` is 6.14 on light and 2.87 on
`#0d1117`, `primary` is the reverse. So a surface picks by its own background, and the two are
the same pair the wordmark uses.

## Light surfaces

The light colours are used by the pull-request comment. **No product screen is designed
light** — see the gaps in `README.md`.

## Typography

Two families only: **Geist** for language, **JetBrains Mono** for anything the machine
produced — paths, commands, hashes, metrics, CLI output. Self-host both.

## Elevation

Cards do not lift on hover. This is an instrument, not a marketing page.

## Motion

**Data values never animate on load.** A coverage number that counts up reads as
decoration and delays the answer.

## Focus

Every interactive element shows its focus outline. Never removed — this is a keyboard-heavy
developer tool.

## CLI output grammar

The canonical surface. This is a specification.

| Glyph | Meaning | Colour | Exit |
|---|---|---|---|
| `✓` | pass | `pass` | 0 |
| `!` | referral, unmeasured, or dropped | `medium` | 4 for a referral |
| `✗` | fail | `critical` | 1 |
| `→` | context line | `faint` | never a verdict |
| `$` | a command the reader can run | `primary` | — |

`$` is specified and unbuilt: no status in `internal/ui` renders it.

**The Exit column describes the verdict, not the row.** A run has exactly one
verdict — it is the last line — and that verdict owns the exit code; a row's
glyph only says how much attention the row wants. The two come apart because
several states want amber while voting differently: a referral exits 4, but an
unmeasured or dropped measurement is amber and votes for nothing. An unmeasured
gate has to be visibly distinct from one that passed, and it has never failed a
build. `internal/ui` is the single implementation of both halves.

- Row shape is glyph, space, label, leader dots, value — **leaders align the value
  column at 34 characters**.
- `--no-color` drops colour and keeps every glyph.
- The last line is always the command, the verdict and the duration
  (`scan passed in 12.4s`, `review referred in 0.3s`). The `identical to CI #4821`
  suffix belongs to parity runs, which are specified and unbuilt.
- A **referral** prints reason, then cause, then a runnable next step. A scanner failure
  prints the tool's own findings instead, which are the reason; extending the three-part form
  to `scan` and `coverage` is specified but not built.

**This grammar is what the binary emits**, from `internal/ui`, for `scan`,
`coverage` and `review` alike.

Anything automated reads `--json` instead, and never the text — which is what
keeps the human surface free to change without coordinating a release
elsewhere. Detail lines are indented for a reason independent of any parser: a
scanner finding quotes source, which can contain anything the source contains,
including something shaped like a verdict.

## Copy and voice

- **Verdict first, then the reason, then the next command.**
  `gate failed — coverage 71% < 80% — run lydite cover --explain`
- The CLI is the canonical voice. Other surfaces quote it; they do not rephrase it.
- Lowercase `lydite` always, including sentence-initially.
- Name a runnable command wherever the user is stuck. Never "contact support".
- No exclamation marks and no congratulation. A pass is `gate passed in 12.4s`.
- Numbers carry units and comparisons: `87% (gate 80%)`, never a bare `87%`.

## Responsive

Not designed. Layouts assume ≥1240px. The *intended* degradation, unconfirmed: sidebar
collapses to icons at ~1100px, metric row 4→2 columns at ~900px, chart row stacks,
findings table becomes a card list.

## Logo

The mark is a faceted violet gem set into a rounded tile of dark stone — lydite is
a stone, and the gem is what a test suite finds in it.

Clear space on all four sides equals one quarter of the tile's height. Approved
backgrounds: white, `#F6F7F8`, `#0D0E10`, `#0d1117` (GitHub's dark canvas). Never
stretch, recolour, rotate, or add shadows or glows — the mark carries its own
lighting, and a second light source reads as a mistake.

**There is no single-colour form, and this is a property of the mark rather than a
gap.** The gem is legible because of facet shading; flattened to one colour it is a
hexagon inside a black square. A surface with one colour to spend uses the wordmark,
which is flat `#181A1D` on light and `#D3D6D8` on dark. Do not commission a mono
lock-up — a brand kit that promises one it cannot honour is worse than one that
states it has none.

| Asset | File |
|---|---|
| Mark | `assets/lydite-mark.svg` — also the app icon and the favicon |
| Mark, circular | `assets/lydite-avatar.svg`, `assets/lydite-avatar-512.png` (organisation avatar) |
| Mark, 64px raster | `assets/lydite-mark-64.png` — nothing lydite renders embeds it; the pull-request comment carries no logo |
| Wordmark | `assets/lydite-wordmark{,-dark}.svg` |
| Wordmark + tagline | `assets/lydite-tagline{,-dark}.svg` |
| Mark + wordmark | `assets/lydite-logo-horizontal{,-dark}.svg` |
| Mark + wordmark + tagline | `assets/lydite-logo-horizontal-tagline{,-dark}.svg` — the README header |
| Stacked | `assets/lydite-logo-stacked{,-dark}.svg` |

Mark colours, measured from the artwork: stone `#050507` → `#5B5E66` across the
facets, gem `#32108F` → `#6930E8` → `#A17AFF`, crown highlight `#B18AFF`, table
`#7650D6`, seat shadow `#1E084E`. The stone's ramp is where the dark surface tokens
above come from.

### Wordmark construction

Kohinoor Telugu Bold, outlined. Lowercase `lydite` always — the wordmark, the binary
and the prose all agree, so nothing downstream has to decide. The `i` tittle is a
true circle and is the one element in the accent while the rest is ink. Tagline:
the same face in caps, `COVERAGE · QUALITY · CONFIDENCE`, with `QUALITY` and both
separators in the accent and the outer two words in ink.

**Every accented element in one file carries one accent**, and the value differs by
background: `#6930E8` on light, `#A17AFF` on dark. Mixing two violets inside a single
lock-up reads as two brands that nearly agree.

**Everything in `assets/` is outlined**, so no shipped file depends on a font being
installed. The type stays editable in `docs/design/source/lydite-brand.svg`, which is
the only file in the tree carrying live `<text>` — editing it needs Kohinoor Telugu
Bold, which ships with macOS and is absent everywhere else.
