package app

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	cli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/core/buildinfo"
	versioncmd "go.vipengele.org/cli/core/command/version"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/update/updatecmd"

	"lydite/lydite/internal/selfupdate"
	"lydite/lydite/internal/ui"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/surface.golden")

// surfaceRoot is the tree the App runs: lydite's commands, then update, then
// the version command the App owns, under a root declaring the standard flags
// newApp opts into — WithJSON's --json and WithNoColor's --no-color, each
// inherited by every command. The App assembles its root afresh on every
// execution and exposes none, so the root is rebuilt here from the same parts.
func surfaceRoot() *spec.Command {
	commands := commands()
	commands = append(commands, updatecmd.Commands(selfupdate.New("dev"))...)
	commands = append(commands, versioncmd.New(buildinfo.Info{}, versioncmd.WithOutputJSON()))
	return &spec.Command{
		Name: "lydite",
		Flags: []spec.Flag{
			spec.BoolFlag("no-color", "do not use colour", spec.Inherited()),
			spec.BoolFlag("json", "write JSON instead of text", spec.Inherited()),
		},
		Commands: commands,
	}
}

// renderSurface lists every command, every flag it accepts — its own and
// those it inherits, --help among them — and the exit codes, in a
// deterministic order, so a change to the CLI surface shows as a golden diff.
func renderSurface() string {
	var b strings.Builder
	b.WriteString("exit codes\n")
	fmt.Fprintf(&b, "  pass=%d\n  fail=%d\n  usage=%d\n  refer=%d\n  incomplete=%d\n  interrupted=%d\n\n",
		ui.ExitPass, ui.ExitFail, cli.ExitUsage, ui.ExitRefer, ui.ExitIncomplete, cli.ExitInterrupted)

	var walk func(c *spec.Command, path string, inherited []spec.Flag)
	walk = func(c *spec.Command, path string, inherited []spec.Flag) {
		fmt.Fprintf(&b, "command %s\n", path)
		visible := slices.Clone(inherited)
		children := slices.Clone(inherited)
		for _, f := range c.Flags {
			visible = append(visible, f)
			if f.Inherited() {
				children = append(children, f)
			}
		}
		lines := []string{helpFlag(visible)}
		for _, f := range visible {
			lines = append(lines, flagLine(f))
		}
		slices.Sort(lines)
		for _, l := range lines {
			b.WriteString(l)
		}
		subs := slices.Clone(c.Commands)
		slices.SortFunc(subs, func(x, y *spec.Command) int { return strings.Compare(x.Name, y.Name) })
		for _, sub := range subs {
			walk(sub, path+" "+sub.Name, children)
		}
	}
	walk(surfaceRoot(), "lydite", nil)
	return b.String()
}

// helpFlag is the --help every command answers, which takes -h unless a flag
// the command accepts already holds it.
func helpFlag(visible []spec.Flag) string {
	short := "h"
	if slices.ContainsFunc(visible, func(f spec.Flag) bool { return f.Shorthand() == "h" }) {
		short = ""
	}
	return fmt.Sprintf("  flag --help shorthand=%q type=bool default=\"false\" hidden=false\n", short)
}

func flagLine(f spec.Flag) string {
	return fmt.Sprintf("  flag --%s shorthand=%q type=%s default=%q hidden=false\n",
		f.Name(), f.Shorthand(), flagType(f.Kind()), defaultText(f.DefaultValue()))
}

// flagType names a kind as pflag names the type of the flag it parses.
func flagType(k spec.FlagKind) string {
	if k == spec.StringSliceKind {
		return "stringSlice"
	}
	return k.String()
}

// defaultText is a default value as pflag prints it.
func defaultText(v any) string {
	switch v := v.(type) {
	case []string:
		return "[" + strings.Join(v, ",") + "]"
	case time.Duration:
		return v.String()
	default:
		return fmt.Sprint(v)
	}
}

// The tree the golden renders is the tree the App runs: every command in it
// answers --help through newApp, and that help names every flag the golden
// lists for it, with its shorthand.
func TestSurfaceIsTheAppsTree(t *testing.T) {
	var walk func(c *spec.Command, path []string, inherited []spec.Flag)
	walk = func(c *spec.Command, path []string, inherited []spec.Flag) {
		visible := slices.Clone(inherited)
		children := slices.Clone(inherited)
		for _, f := range c.Flags {
			visible = append(visible, f)
			if f.Inherited() {
				children = append(children, f)
			}
		}
		if len(path) > 0 {
			t.Run(strings.Join(path, " "), func(t *testing.T) {
				var out, errOut strings.Builder
				code := newApp(buildinfo.Info{Version: "dev"}, commands()...).ExecuteArgs(&spec.Env{
					Stdout:    &out,
					Stderr:    &errOut,
					LookupEnv: os.LookupEnv,
				}, append(slices.Clone(path), "--help"))
				if code != 0 {
					t.Fatalf("--help exit code = %d, want 0\nstderr: %s", code, errOut.String())
				}
				help := out.String()
				for _, f := range visible {
					name := "--" + f.Name()
					if s := f.Shorthand(); s != "" {
						name = "-" + s + ", " + name
					}
					if !strings.Contains(help, name+" ") && !strings.Contains(help, name+"[") {
						t.Errorf("help names no %s:\n%s", name, help)
					}
				}
			})
		}
		for _, sub := range c.Commands {
			walk(sub, append(slices.Clone(path), sub.Name), children)
		}
	}
	walk(surfaceRoot(), nil, nil)
}

func TestCLISurface(t *testing.T) {
	got := renderSurface()
	const golden = "testdata/surface.golden"
	if *updateGolden {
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
