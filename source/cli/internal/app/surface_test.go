package app

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"lydite/lydite/internal/ui"
)

var update = flag.Bool("update", false, "rewrite testdata/surface.golden")

// renderSurface lists every command, its flags and the exit codes, in a
// deterministic order, so a change to the CLI surface shows as a golden diff.
func renderSurface() string {
	root := newRootCmd()
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()

	var b strings.Builder
	b.WriteString("exit codes\n")
	fmt.Fprintf(&b, "  pass=%d\n  fail=%d\n  refer=%d\n  incomplete=%d\n\n",
		ui.ExitPass, ui.ExitFail, ui.ExitRefer, ui.ExitIncomplete)

	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.InitDefaultHelpFlag()
		fmt.Fprintf(&b, "command %s\n", c.CommandPath())
		c.LocalFlags().VisitAll(func(f *pflag.Flag) { writeFlag(&b, f) })
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	return b.String()
}

func writeFlag(b *strings.Builder, f *pflag.Flag) {
	fmt.Fprintf(b, "  flag --%s shorthand=%q type=%s default=%q hidden=%t\n",
		f.Name, f.Shorthand, f.Value.Type(), f.DefValue, f.Hidden)
}

func TestCLISurface(t *testing.T) {
	got := renderSurface()
	const golden = "testdata/surface.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("CLI surface changed; rerun with -update to accept.\n--- got ---\n%s", got)
	}
}
