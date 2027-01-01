package scanstages

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/kotlin"
	"lydite/lydite/internal/runner"
)

// kotlinTree is a git repository of one Gradle module per named directory, each
// locking one dependency where locked says so.
func kotlinTree(t *testing.T, locked map[string]bool) string {
	t.Helper()
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	for dir, lock := range locked {
		files := map[string]string{"build.gradle.kts": "plugins {}\n"}
		if lock {
			files["gradle.lockfile"] = "com.example:lib:1.0=compileClasspath,runtimeClasspath\nempty=\n"
		}
		for name, content := range files {
			p := filepath.Join(root, dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

// vulnerableOSV answers one advisory against every query.
func vulnerableOSV(t *testing.T) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/querybatch" {
			_, _ = io.WriteString(w, `{"results":[{"vulns":[{"id":"GHSA-test"}]}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"GHSA-test","summary":"bad"}`)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func TestKotlinRunsOSVInAFullScanAndADependenciesOnlyOne(t *testing.T) {
	dir := kotlinTree(t, map[string]bool{".": true})
	url := vulnerableOSV(t)
	accept := []config.IgnoredAdvisory{{ID: "GHSA-test", Package: "com.example:lib", Reason: "unreachable"}}
	for _, dependenciesOnly := range []bool{false, true} {
		for _, ignore := range [][]config.IgnoredAdvisory{nil, accept} {
			plan := []Planned{{Component: component.Component{Name: "app"}, Lang: runner.Kotlin, Disposition: Scan,
				Dir: dir, Ignore: ignore, OSVBaseURL: url}}
			out, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{},
				DependenciesOnly: dependenciesOnly, Diagnostics: io.Discard})
			if err != nil {
				t.Fatal(err)
			}
			got := out.Checks[0]
			if len(got.Results) != 1 || got.Results[0].Name != "osv(app)" || got.Results[0].Ok() != (ignore != nil) {
				t.Errorf("dependenciesOnly=%v ignore=%v: results = %+v", dependenciesOnly, ignore, got.Results)
			}
			if len(got.Crashes) != 0 {
				t.Errorf("crashes = %+v, want none over a locked tree", got.Crashes)
			}
		}
	}
}

func TestKotlinComponentsShareOneOSVTimeBudget(t *testing.T) {
	old := kotlin.OSVBudget
	kotlin.OSVBudget = 200 * time.Millisecond
	t.Cleanup(func() { kotlin.OSVBudget = old })

	var requests atomic.Int32
	stalled := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		// The server notices the client leaving only once the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(stalled.Close)
	dir := kotlinTree(t, map[string]bool{".": true})
	var plan []Planned
	for _, name := range []string{"a", "b", "c"} {
		plan = append(plan, Planned{Component: component.Component{Name: name}, Lang: runner.Kotlin,
			Disposition: Scan, Dir: dir, OSVBaseURL: stalled.URL})
	}

	out, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, Diagnostics: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range out.Checks {
		if r := got.Results[0]; !r.Crashed || !strings.Contains(r.Detail, "OSV time budget of 200ms was spent") {
			t.Errorf("result = %+v, want it crashed on the spent budget", r)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("sent %d requests, want the first component's alone", got)
	}
}

func TestKotlinComponentsReadASharedAdvisoryOnce(t *testing.T) {
	var reads atomic.Int32
	osv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			reads.Add(1)
			_, _ = io.WriteString(w, `{"id":"GHSA-test","summary":"bad"}`)
			return
		}
		_, _ = io.WriteString(w, `{"results":[{"vulns":[{"id":"GHSA-test"}]}]}`)
	}))
	t.Cleanup(osv.Close)
	var plan []Planned
	for _, name := range []string{"a", "b"} {
		plan = append(plan, Planned{Component: component.Component{Name: name}, Lang: runner.Kotlin,
			Disposition: Scan, Dir: kotlinTree(t, map[string]bool{".": true}), OSVBaseURL: osv.URL})
	}

	out, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, Diagnostics: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range out.Checks {
		if r := got.Results[0]; r.Crashed || len(r.Findings) != 1 || r.Findings[0].Rule != "GHSA-test" {
			t.Errorf("result = %+v, want the shared advisory found", r)
		}
	}
	if got := reads.Load(); got != 1 {
		t.Errorf("read the advisory %d times, want once for both components", got)
	}
}

// A module that loses its lock leaves its open advisories unread, so the gate
// is not one whose missing claims say anything.
func TestAPartlyLockedKotlinComponentCountsAsCrashed(t *testing.T) {
	plan := []Planned{{Component: component.Component{Name: "app"}, Lang: runner.Kotlin, Disposition: Scan,
		Dir: kotlinTree(t, map[string]bool{"a": true, "b": false}), OSVBaseURL: vulnerableOSV(t),
		Ignore: []config.IgnoredAdvisory{{ID: "GHSA-test", Package: "com.example:lib", Reason: "unreachable"}}}}
	out, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, Diagnostics: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	got := out.Checks[0]
	if !got.Results[0].Ok() || got.Results[0].Unmeasured == "" {
		t.Errorf("result = %+v, want one that found nothing in what it could read", got.Results[0])
	}
	if want := []contract.Crash{{Gate: "osv", Component: "app"}}; !slices.Equal(got.Crashes, want) {
		t.Errorf("crashes = %+v, want %+v", got.Crashes, want)
	}
}

func TestPlanHandsKotlinItsIgnoreListAndNoOSVServer(t *testing.T) {
	cfg := config.Default()
	cfg.Kotlin.Advisories.Ignore = []config.IgnoredAdvisory{{ID: "GHSA-test", Package: "a:b", Reason: "r"}}
	in := PlanComponentsIn{Dir: t.TempDir(), Config: cfg, Environment: testEnvironment{},
		File: component.File{Components: []component.Component{{Name: "app", Dir: ".", Runner: runner.GradleKotlin}}}}
	out, err := PlanComponents(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	p := out.Plan[0]
	if p.Disposition != Scan || !slices.Equal(p.Ignore, cfg.Kotlin.Advisories.Ignore) || p.OSVBaseURL != "" {
		t.Errorf("plan = %+v, want a scan carrying the ignore list and the public API", p)
	}
	licences, err := GateLicences(context.Background(), GateLicencesIn{Dir: in.Dir, Plan: out.Plan, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if licences.Licences[0].Gated {
		t.Error("kotlin has no licence gate to run")
	}

	in.Config.Kotlin.Enabled = false
	if out, err = PlanComponents(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if out.Plan[0].Disposition != Disabled {
		t.Errorf("disposition = %s, want kotlin.enabled: false to switch it off", out.Plan[0].Disposition)
	}
}
