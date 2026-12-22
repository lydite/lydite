package typescript

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/finding"
)

//go:embed biome.json
var biomeConfig []byte

// The pin manifest — see the package doc in typescript.go for why the version
// lives in package.json rather than a Go constant.
var (
	//go:embed biome-pin/package.json
	biomePackageJSON []byte
	//go:embed biome-pin/package-lock.json
	biomePackageLock []byte
)

// PinnedInputs answers every pin this package holds, and the Biome
// configuration lydite lints with, for the ruleset identity a report is
// measured under. A pin is keyed by the manifest directory Dependabot watches
// and the tool, and carries the whole embedded manifest; its lockfile, which
// decides what `npm ci` installs, is its own entry beside it.
func PinnedInputs() map[string]string {
	const dir = "source/cli/internal/typescript/"
	pins := map[string]string{
		dir + "biome-pin/biome":                   string(biomePackageJSON),
		dir + "biome-pin/biome/package-lock.json": string(biomePackageLock),
		dir + "biome.json":                        string(biomeConfig),
	}
	maps.Copy(pins, apiExtractorPinnedInputs(dir))
	return pins
}

// biomeReport mirrors the subset of `biome lint --reporter=json` lydite reads.
//
// Two things about this shape were confirmed against Biome 2.5.8 directly
// rather than from the docs, because both are easy to guess wrong:
// location.path is a plain string relative to the directory Biome ran in (not
// an object with a `file` key), and `category` — not the message — is the only
// field that identifies which rule fired.
type biomeReport struct {
	Diagnostics []biomeDiagnostic `json:"diagnostics"`
}

type biomeDiagnostic struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Category string `json:"category"`
	Location struct {
		Path  string `json:"path"`
		Start struct {
			Line   int `json:"line"`
			Column int `json:"column"`
		} `json:"start"`
	} `json:"location"`
}

// reportableBiome decides whether a diagnostic is something lydite should fail
// on. lydite lints with its own bundled config, so a complaint about the
// scanned project's Biome setup is one about the setup lydite imposes rather
// than a defect in the code.
//
// Only the two groups lydite's bundled config enables count. In particular
// this drops:
//
//   - suppressions/*: Biome reports `suppressions/unused` for a `biome-ignore`
//     comment naming a rule that isn't enabled, and a project migrating to
//     Biome is full of suppressions for rules lydite deliberately doesn't run.
//   - any lint/* group outside security and correctness. A nested biome.json in
//     the scanned repository that declares `"root": false` is *merged* into
//     lydite's config by Biome, so a project can inject its own style rules
//     into the run. Filtering by category is what contains that.
//
// The same merge is a limitation in the other direction that cannot be closed
// from here: a nested config can set `"security": "off"` and silently narrow
// what lydite checks.
//
// Everything that is *not* a rule opinion is kept: a file lydite could not
// actually lint is worth knowing about, and dropping it is worse than a false
// positive. This is deliberately a denylist of opinion categories rather than an
// allowlist of failure categories, because the failure categories are open-ended
// and every one missed is silent. Two were found the hard way: `parse` (a .ts
// file with a syntax error) and `internalError/io` (a source file lydite cannot
// read, which Biome reports with summary.errors == 0, so not even the exit code
// gives it away). Both produced count == 0, which clears the error and prints
// "no findings" — a package where nothing was linted reporting as a clean pass.
// An allowlist would have had to guess `configuration`, `deserialize` and
// whatever a future Biome adds; this way an unknown category fails loudly.
func reportableBiome(category string) bool {
	switch {
	case strings.HasPrefix(category, "lint/security/"),
		strings.HasPrefix(category, "lint/correctness/"):
		return true
	case strings.HasPrefix(category, "lint/"),
		strings.HasPrefix(category, "assist/"),
		strings.HasPrefix(category, "suppressions/"),
		category == "format":
		// Rule opinions lydite never asked for: other lint groups (which a
		// nested `"root": false` config can merge in), assist and formatter
		// output, and suppressions/unused firing on the project's own
		// biome-ignore comments for rules we do not enable.
		return false
	default:
		return true
	}
}

// ensureBiome installs the pinned Biome from biome-pin/ into the cache.
func ensureBiome(ctx context.Context, env []string) (string, error) {
	return ensureNPMToolchain(ctx, env, "biome", "biome", biomePackageJSON, biomePackageLock)
}

// biomeConfigPattern names the directory a run's config is written to.
const biomeConfigPattern = ".lydite-biome-*"

// biomeConfigName is the config's file name in that directory. Biome does not
// discover a file of this name, so a leftover copy is never read as a nested
// root configuration.
const biomeConfigName = "lydite-biome.json"

// withBiomeConfig writes the bundled config into a fresh directory inside dir,
// hands run its absolute path, and removes the directory once run returns.
//
// The config sits inside the component because Biome applies its parser options,
// tailwindDirectives among them, only to files inside the project the config
// sits in. A component that refuses the write (no permission, or a read-only
// filesystem) has the directory made in the system temporary directory instead.
// The limit there: lint rules and files.includes apply, parser options do not,
// so a Tailwind stylesheet reports `parse` and fails the run, and Biome reads no
// nested config, so what one excludes is linted.
//
// A process killed by SIGKILL leaves the directory behind, holding one JSON file
// that lints clean. biome.json excludes no directory of that name, because
// whatever a repository puts in one is linted like the rest of its source.
func withBiomeConfig(dir string, run func(configPath string) executil.Result) (executil.Result, error) {
	// Absolute, because Biome runs in dir and would resolve a relative config
	// path a second time from there.
	abs, err := filepath.Abs(dir)
	if err != nil {
		return executil.Result{}, err
	}
	tmp, err := os.MkdirTemp(abs, biomeConfigPattern)
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
		tmp, err = os.MkdirTemp("", biomeConfigPattern)
	}
	if err != nil {
		return executil.Result{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := writeBiomeConfig(tmp); err != nil {
		return executil.Result{}, err
	}
	return run(filepath.Join(tmp, biomeConfigName)), nil
}

// writeBiomeConfig creates the bundled config in dir and refuses an entry
// already at its name. The component directory holding dir is shared, so a
// write that followed a symlink planted there would truncate its target.
func writeBiomeConfig(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	out, err := root.OpenFile(biomeConfigName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := out.Write(biomeConfig); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// biomeNestedRootConfig is the message Biome prints, alongside a non-zero exit
// and no report at all, when the scanned tree holds a biome.json or
// biome.jsonc in a subdirectory that doesn't declare itself non-root.
const biomeNestedRootConfig = "Found a nested root configuration"

// lintDirBiome runs Biome over one package and reports only lydite's own
// findings.
//
// [lydite:exclude_from_coverage][
// the self-scan runs Biome over source/cloud-services on every run; a
// unit test here would test the machine's Biome rather than lydite's
// invocation, which internal/typescript's own tests assert as argv]
func lintDirBiome(ctx context.Context, dir string, env []string, biomeBin string) executil.Result {
	out, err := os.CreateTemp("", "lydite-biome-*.json")
	if err != nil {
		// Detail as well as Err, for the reason the install failure carries
		// one: report() prints Detail under a failing row and nothing else,
		// so a bare Err renders as `✗ biome` with the cause in neither the
		// terminal nor --json.
		return executil.Result{Name: GateBiome, Err: err, Detail: err.Error(), Crashed: true}
	}
	outPath := out.Name()
	_ = out.Close()
	defer func() { _ = os.Remove(outPath) }()

	// --reporter-file keeps the machine-readable report out of the combined
	// stdout/stderr stream: Biome writes its own diagnostics there, including
	// an "experimental reporter" notice, which JSON parsing must not trip over.
	r, err := withBiomeConfig(dir, func(configPath string) executil.Result {
		return executil.RunEnv(ctx, dir, env, biomeBin, "lint",
			"--config-path", configPath, "--reporter", "json", "--reporter-file", outPath, ".")
	})
	if err != nil {
		return executil.Result{Name: GateBiome, Err: err, Detail: err.Error(), Crashed: true}
	}
	r.Name = GateBiome

	// A nested biome.json aborting the run before anything is linted must not
	// read as a pass, and must not read as a findings failure either — it is a
	// fixable configuration conflict, so say exactly that and what fixes it.
	//
	// --config-path does not suppress this abort for a config inside the
	// component.
	if !r.Ok() && strings.Contains(r.Output, biomeNestedRootConfig) {
		r.Err = fmt.Errorf("nested biome.json conflicts with lydite's bundled config")
		r.Detail = "Biome refused to run: a configuration below this package is treated as a second root config.\n" +
			"Add \"root\": false and \"extends\": \"//\" to it: Biome then merges it into lydite's\n" +
			"config, and without \"extends\" lydite's parser options do not reach the files under it."
		r.Crashed = true
		return r
	}

	data, readErr := os.ReadFile(outPath) // #nosec G304 -- outPath is our own CreateTemp result, not user input
	if readErr != nil {
		// No report to read: leave Biome's own exit status and output as-is
		// rather than inventing a verdict.
		r.Crashed = true
		return r
	}
	var report biomeReport
	if jsonErr := json.Unmarshal(data, &report); jsonErr != nil {
		r.Crashed = true
		return r
	}

	// Whatever the error set below says: that error is how this wrapper
	// reports findings, and a report that parsed is a crash only where Biome
	// itself says it could not lint something.
	r.Crashed = biomeIncomplete(report)
	findings := biomeFindings(dir, report)
	if len(findings) == 0 {
		r.Err = nil
		return r
	}
	var b strings.Builder
	for _, f := range findings {
		fmt.Fprintf(&b, "%s:%d  %s  %s\n", f.Path, f.Line, f.Rule, f.Message)
	}
	r.Findings = findings
	// Detail, not Output: Output is Biome's own stream, which already reached
	// the terminal and holds no findings, and overwriting it would discard the
	// raw log the run artifact keeps. These findings exist nowhere else, so
	// they are what report() has to print.
	r.Detail = b.String()
	r.Err = fmt.Errorf("%d finding(s)", len(findings))
	return r
}

// biomeIncomplete reports whether a parsed report says Biome did not lint
// everything it was given.
//
// Every reportable diagnostic outside the two lint groups lydite enables is,
// by reportableBiome's own reasoning, a statement about Biome rather than a
// rule opinion — `parse` for a file with a syntax error, `internalError/io` for
// one it could not read, and whatever a future Biome adds. Each is a file whose
// own claims are missing from the report rather than cleared, whether or not
// the diagnostic itself carries a location.
func biomeIncomplete(report biomeReport) bool {
	for _, d := range report.Diagnostics {
		if !reportableBiome(d.Category) {
			continue
		}
		if !strings.HasPrefix(d.Category, "lint/") {
			return true
		}
	}
	return false
}

// biomeFindings is every reportable diagnostic as a located claim.
//
// Every scanner reports its findings as data, and Biome is the one whose
// findings lydite also *renders*: its report goes to a file so that its own
// chatter cannot corrupt the JSON, so nothing streams and Result.Detail is the
// only place they exist. Every other tool prints its own and leaves Detail
// empty — see ADR 0032. The prose under this row is therefore rendered from
// the claims rather than beside them, so a consumer anchoring and a human
// reading see one derivation.
//
// The site is the rule with the text it fired on, read from the tree rather
// than from the report: Biome states a path, a line and a category, and the
// code on that line is lydite's to look up. The rule alone would make every
// occurrence of one rule in one file the same claim, and the text alone would
// merge two rules firing on one line.
func biomeFindings(dir string, report biomeReport) []contract.Finding {
	src := finding.NewSource(dir)
	var out []contract.Finding
	for _, d := range report.Diagnostics {
		if !reportableBiome(d.Category) {
			continue
		}
		path := filepath.ToSlash(d.Location.Path)
		if path == "" || d.Location.Start.Line < 1 {
			// reportableBiome deliberately keeps what is not a rule opinion,
			// which includes a parse failure and a file Biome could not read.
			// Those fail the row and are the reason it fails, and they locate
			// nothing: a claim carrying line 0 of the component's own
			// directory is not one anything can anchor or tell from the next.
			continue
		}
		out = append(out, contract.Finding{
			Gate:     GateBiome,
			Path:     path,
			Line:     d.Location.Start.Line,
			Rule:     d.Category,
			Severity: d.Severity,
			Message:  d.Message,
			Site:     d.Category + "\x1f" + src.Line(path, d.Location.Start.Line),
		})
	}
	finding.Number(out)
	return out
}
