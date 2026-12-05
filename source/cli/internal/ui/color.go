package ui

import "fmt"

// palette resolves a Status to an ANSI colour, or to nothing at all.
//
// Colour is the only part of the grammar that is ever dropped. Glyphs stay
// under --no-color, because they carry the verdict and colour only reinforces
// it — a reader piping lydite through a pager must still be able to tell a
// pass from a referral.
type palette struct {
	enabled bool
}

// Colours are the design system's, quoted from docs/design/tokens.md rather
// than approximated onto the 16-colour palette: the amber and the red are
// close enough in a default terminal theme that rounding them collapses
// "needs a human" and "you broke something" into the same signal.
var statusRGB = map[Status][3]int{
	StatusPass:       {0x16, 0xC7, 0x9A},
	StatusFail:       {0xF2, 0x42, 0x6E},
	StatusRefer:      {0xF0, 0xB4, 0x29},
	StatusUnmeasured: {0xF0, 0xB4, 0x29},
	StatusDropped:    {0xF0, 0xB4, 0x29},
	StatusNew:        {0x6E, 0x75, 0x94},
	StatusContext:    {0x6E, 0x75, 0x94},
}

func (p palette) paint(s Status, text string) string {
	rgb, ok := statusRGB[s]
	if !p.enabled || !ok || text == "" {
		return text
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", rgb[0], rgb[1], rgb[2], text)
}
