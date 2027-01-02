package app

import (
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/kotlin"
	"lydite/lydite/internal/licence"
	"lydite/lydite/internal/reviewdecision"
	"lydite/lydite/internal/runner"
	scanstages "lydite/lydite/internal/stages/scan"
	"lydite/lydite/internal/ui"
)

// With no lockfile nothing is queried, and a green osv row would say the
// dependencies had been checked.
func TestScanOfAKotlinComponentWithNoLockfileIsUnmeasured(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	writeLydite(t, dir, config.FileName, "semgrep:\n  enabled: false\nsecrets:\n  enabled: false\n")
	writeLydite(t, dir, component.FileName, "components:\n  - name: app\n    dir: .\n    lang: kotlin\n")
	writeLydite(t, dir, "build.gradle.kts", "plugins {}\n")

	for _, args := range [][]string{nil, {"--dependencies-only"}} {
		run := executeCmd(context.Background(), newScanCmd(), append([]string{"scan", "--dir", dir, "--json"}, args...)...)
		if run.Err != nil {
			t.Fatalf("scan %v: %v", args, run.Err)
		}
		var doc struct {
			Rows []struct {
				Status, Label, Value string
				Detail               []string
			} `json:"rows"`
			Crashed []contract.Crash `json:"crashed"`
		}
		if err := json.Unmarshal([]byte(run.Stdout), &doc); err != nil {
			t.Fatalf("parsing the report: %v", err)
		}
		seen := map[string]bool{}
		for _, r := range doc.Rows {
			seen[r.Label] = true
			switch r.Label {
			case "osv(app)":
				if r.Status != string(contract.StatusUnmeasured) || !strings.Contains(r.Value, "gradle.lockfile") ||
					!strings.Contains(strings.Join(r.Detail, "\n"), "no linter or SAST check covers Kotlin") {
					t.Errorf("osv row = %+v, want unmeasured, naming the lockfile and what is not covered", r)
				}
			case "licence(app)":
				if r.Status != string(contract.StatusContext) || !strings.Contains(r.Value, "licence.policy.allow") {
					t.Errorf("licence row = %+v, want context naming the policy nobody stated", r)
				}
			case "scan":
				if strings.HasPrefix(r.Value, "nothing ran — no declared") {
					t.Errorf("row = %+v, but the component's language is checked and switched on", r)
				}
			}
		}
		if !seen["osv(app)"] || !seen["licence(app)"] {
			t.Errorf("rows = %+v, want osv(app) and licence(app)", doc.Rows)
		}
		found := false
		for _, c := range doc.Crashed {
			found = found || c == contract.Crash{Gate: "osv", Component: "app"}
		}
		if !found {
			t.Errorf("crashed = %+v, want osv(app): nothing was read to resolve a finding by", doc.Crashed)
		}
	}
}

// A Kotlin licence row states what was checked, and a failing one still names
// what it could not decide and what the gate noted.
func TestTheKotlinLicenceRowStatesItsScopeAndEverythingUndecided(t *testing.T) {
	pairs := []licence.Dependency{{Package: "g:copyleft", Version: "1", Licence: "GPL-3.0-only"}}
	for name, tc := range map[string]struct {
		comparison licence.Comparison
		status     contract.Status
		says       string
		scoped     bool
	}{
		"pass": {licence.Comparison{Verdict: licence.VerdictPass, Notes: []string{"a note"}},
			contract.StatusPass, "passed", true},
		"fail": {licence.Comparison{Verdict: licence.VerdictFail, Pairs: pairs, Reason: "a licence could not be fetched", Notes: []string{"a note"}},
			contract.StatusFail, "not all of it was decided: a licence could not be fetched", true},
		"unmeasured": {licence.Comparison{Verdict: licence.VerdictUnmeasured, Reason: "a module has no lock state", Notes: []string{"a note"}},
			contract.StatusUnmeasured, "a module has no lock state", true},
		"context": {licence.Comparison{Verdict: licence.VerdictContext, Notes: []string{"a note"}},
			contract.StatusContext, "no diff base", true},
		"not configured": {licence.Comparison{Verdict: licence.VerdictNotConfigured},
			contract.StatusContext, "not configured", false},
	} {
		rep := ui.NewReport("scan")
		recordLicence(rep, "app", runner.Kotlin, scanstages.LicenceVerdict{Gated: true, Comparison: tc.comparison})
		row := rep.Rows()[0]
		if row.Status != tc.status || !strings.Contains(row.Value, tc.says) {
			t.Errorf("%s: row = %+v, want %q saying %q", name, row, tc.status, tc.says)
		}
		if got := slices.Contains(row.Detail, kotlinLicenceScope); got != tc.scoped {
			t.Errorf("%s: scope stated = %v in %q", name, got, row.Detail)
		}
		if tc.scoped && !slices.Contains(row.Detail, "a note") {
			t.Errorf("%s: detail = %q, want the note", name, row.Detail)
		}
	}
}

// An exemption needs the licence gate to have passed, so a Kotlin row that
// decided nothing blocks it.
func TestOnlyAPassingKotlinLicenceRowIsEvidence(t *testing.T) {
	for verdict, want := range map[licence.Verdict]bool{licence.VerdictPass: true, licence.VerdictUnmeasured: false} {
		dir := t.TempDir()
		writeLydite(t, dir, component.FileName, "components:\n  - name: app\n    dir: .\n    lang: kotlin\n")
		rep := ui.NewReport("scan")
		rep.Add(ui.Row{Status: contract.StatusPass, Label: kotlin.GateOSV + "(app)"})
		recordLicence(rep, "app", runner.Kotlin, scanstages.LicenceVerdict{
			Gated: true, Comparison: licence.Comparison{Verdict: verdict, Reason: "why"},
		})
		saveDocument(dir, rep)
		got, warnings := reviewdecision.ScanEvidence(dir, []string{reportsDir(dir)}, commandScanReader{})
		if got != want || len(warnings) != 0 {
			t.Errorf("%s: evidence = %v (%q), want %v", verdict, got, warnings, want)
		}
	}
}
