package app

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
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
				if r.Status != string(contract.StatusUnmeasured) || !strings.Contains(r.Value, "no licences for Kotlin") {
					t.Errorf("licence row = %+v, want unmeasured for Kotlin's own reason", r)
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
