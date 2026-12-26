---
version: alpha
name: lydite
colors:
  primary: "#A17AFF"
  primary-on-light: "#6930E8"
  primary-pressed: "#5924BD"
  link-hover: "#D2C0FF"
  background: "#0D0E10"
  surface: "#151619"
  raised: "#1C1E21"
  border: "#24262A"
  border-strong: "#35383E"
  text: "#D3D6D8"
  muted: "#9A9DA3"
  faint: "#767980"
  light-canvas: "#F6F7F8"
  light-surface: "#FFFFFF"
  light-sunken: "#EEF0F1"
  light-border: "#E0E2E4"
  light-text: "#181A1D"
  light-muted: "#5A5E63"
  light-faint: "#787B82"
  pass: "#16C79A"
  critical: "#F2426E"
  high: "#FF7A45"
  medium: "#F0B429"
  low: "#35C4E8"
  info: "#9A9DA3"
typography:
  display:
    fontFamily: Geist
    fontSize: 44px
    fontWeight: 600
    lineHeight: 1.05
    letterSpacing: -0.03em
  h1:
    fontFamily: Geist
    fontSize: 28px
    fontWeight: 600
    lineHeight: 1.2
    letterSpacing: -0.02em
  h2:
    fontFamily: Geist
    fontSize: 18px
    fontWeight: 600
    lineHeight: 1.3
    letterSpacing: -0.02em
  body:
    fontFamily: Geist
    fontSize: 15px
    fontWeight: 400
    lineHeight: 1.6
  ui:
    fontFamily: Geist
    fontSize: 13.5px
    fontWeight: 400
    lineHeight: 1.4
  mono:
    fontFamily: JetBrains Mono
    fontSize: 13px
    fontWeight: 400
    lineHeight: 1.55
  eyebrow:
    fontFamily: Geist
    fontSize: 11px
    fontWeight: 500
    letterSpacing: 0.14em
spacing:
  xs: 4px
  sm: 8px
  md: 12px
  lg: 20px
  xl: 32px
  2xl: 56px
  3xl: 88px
rounded:
  chip: 4px
  button: 8px
  panel: 12px
  card: 14px
  pill: 999px
components:
  page:
    backgroundColor: "{colors.background}"
    textColor: "{colors.text}"
    typography: "{typography.body}"
  card:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    rounded: "{rounded.card}"
  banner:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    rounded: "{rounded.panel}"
  popover:
    backgroundColor: "{colors.raised}"
    textColor: "{colors.text}"
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.background}"
    typography: "{typography.ui}"
    rounded: "{rounded.button}"
---

# lydite design

How the Report, the pull request comment and the command line look and sound. This file is the authority for
the design values: a value that differs from it in the code is a defect. The reasoning behind the values, the
logo rules and the grammar of the command line are in [docs/design/tokens.md](docs/design/tokens.md).

The Report carries the values in `source/web/report/src/theme/tokens.ts`, and the command line in
`source/cli/internal/ui/color.go`.

## Overview

`lydite` is an instrument for developers, not a marketing page. The idea that organises it is parity between
a local run and CI: wherever a result appears, the surface also says whether it matches CI.

The command line is the canonical surface. The Report and the pull request comment quote it and do not
rephrase it.

## Colors

- **One accent per background.** `primary` on dark, `primary-on-light` on light. Neither reads well enough
  on the other's background, and the two never appear together.
- **Pressed and hover.** `primary-pressed` is a pressed control, `link-hover` a link under the pointer on
  dark. Selected text is on `rgba(105,48,232,0.4)`.
- **The brand gradient** is `linear-gradient(135deg, #32108F 0%, #6930E8 55%, #A17AFF 100%)`, for marketing
  accents only.
- **`raised`** is also the track of a bar or a progress line.
- **The Report is dark only.** The light colours are for the pull request comment, which sits in GitHub's
  own light page. No product screen is designed light.
- **Severity has its own colours**, `critical` to `info`, and never relies on them alone: a glyph or a label
  always says it too. `pass` is a gate that passed.
- **A status fill** is the status colour at 14% alpha, with its text and glyph at full strength.
- **Text on a filled accent** is `background`, not white: white on `primary` is under 3:1.

## Typography

Two families. Geist is for language. JetBrains Mono is for anything the machine produced: paths, commands,
hashes, metrics and output. Both are self-hosted, so the Report makes no font request.

`display` is for a hero or page title, `h1` for a screen, `h2` for a card or section, `body` for prose, `ui`
for controls and table cells (500 for emphasis), and `eyebrow` for table headers and labels.

## Layout

Screens assume a width of at least 1240px. Nothing narrower is designed, so do not infer it from these
tokens.

## Elevation & Depth

A card or panel is flat, with a border and no shadow, and does not lift on hover. A dropdown or popover uses
`0 6px 20px rgba(0,0,0,0.35)`. A modal uses `0 24px 60px rgba(0,0,0,0.55)`.

## Shapes

Chips use `chip`, buttons and navigation `button`, banners, terminals and panels `panel`, cards `card`, and
pills `pill`.

## Motion & Micro-interaction

120ms for a small change, 180ms as the standard and 260ms for an entrance, all with
`cubic-bezier(.2,.8,.3,1)`. A spinner turns in 900ms, linear. Reduced motion switches the transitions off.

Data values never animate on load: a number that counts up delays the answer.

## Voice & Content Strategy

- The verdict first, then the reason, then a command the reader can run.
- `lydite` is lowercase everywhere, at the start of a sentence too.
- A number carries its unit and its comparison: `87% (gate 80%)`, not `87%`.
- No exclamation marks and no congratulation. A pass is `gate passed in 12.4s`.
- A missing measurement says what is missing and why. It is never a blank panel or a zero.

## Components

- Components come from the vipengele library, themed in `source/web/report/src/theme/theme.ts`. Look there
  before building one (`.agentic-toolkit/definitions/rules/reuse-vipengele-before-building-ui-or-library-code.md`).
- Every interactive element shows a 2px focus outline at a 2px offset, in the accent for its background.

Known deviations, each tracked: severity pills do not use the severity colours
([#586](https://github.com/lydite/lydite/issues/586)), and the terminal paints context rows in another grey
([#587](https://github.com/lydite/lydite/issues/587)).

## Do's and Don'ts

- Do pair every severity colour with a glyph or a label.
- Do name a runnable command wherever the reader is stuck.
- Don't remove the focus outline.
- Don't draw a gap in a trend as a zero or join the line across it.
- Don't copy styles from the prototypes in `docs/design/reference`.
- Don't make a single-colour version of the logo mark. Use the wordmark.
