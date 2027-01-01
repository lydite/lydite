package scanstages

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/kotlin"
	"lydite/lydite/internal/licence"
	"lydite/lydite/internal/maven"
	"lydite/lydite/internal/runner"
)

// gateKotlin is the stage's verdicts over one Kotlin component per directory,
// and the POMs it asked for. An artifact's name is the licence its POM names,
// "none" is one naming none and "down" one that cannot be fetched.
func gateKotlin(t *testing.T, root, baseSHA string, cfg config.Config, changed map[string][]int, dirs ...string) ([]LicenceVerdict, []string) {
	t.Helper()
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Path, "/")
		id, version := parts[len(parts)-3], parts[len(parts)-2]
		asked = append(asked, id+" "+version)
		switch id {
		case "down":
			w.WriteHeader(http.StatusForbidden)
		case "none":
			_, _ = fmt.Fprint(w, "<project/>")
		default:
			_, _ = fmt.Fprintf(w, "<project><licenses><license><name>%s</name></license></licenses></project>", id)
		}
	}))
	t.Cleanup(server.Close)
	in := GateLicencesIn{Dir: root, BaseSHA: baseSHA, Config: cfg, Changed: changed}
	for _, dir := range dirs {
		in.Plan = append(in.Plan, licenceEntry(root, dir, dir, runner.Kotlin, executil.Env{}))
	}
	session := kotlin.NewLicenceSession(maven.New(server.URL, server.URL))
	out, err := gateLicences(context.Background(), in, licenceGatesSharing(session))
	if err != nil {
		t.Fatal(err)
	}
	return out.Licences, asked
}

func lockfile(coordinates ...string) string {
	out := ""
	for _, c := range coordinates {
		out += "g:" + c + "=runtimeClasspath\n"
	}
	return out + "empty=compileClasspath\n"
}

// A bucket is named as crashed for every verdict that is not a complete answer,
// so the ledger neither resolves what is open in it nor seeds a zero.
func TestTheKotlinLicenceGateIsCrashedUnlessItDecidedEverything(t *testing.T) {
	for name, tc := range map[string]struct {
		head, base string
		noBase     bool
		verdict    licence.Verdict
		crashed    bool
	}{
		"introduced":                         {head: lockfile("GPL-3.0-only:1"), base: lockfile("MIT:1"), verdict: licence.VerdictFail},
		"introduced, and a failed fetch":     {head: lockfile("GPL-3.0-only:1", "down:1"), base: lockfile("MIT:1"), verdict: licence.VerdictFail, crashed: true},
		"a failed fetch":                     {head: lockfile("down:1"), base: lockfile("MIT:1"), verdict: licence.VerdictUnmeasured, crashed: true},
		"grandfathered and unreadable":       {head: lockfile("none:2"), base: lockfile("none:1"), verdict: licence.VerdictUnmeasured, crashed: true},
		"an unreadable base lockfile":        {head: lockfile("MIT:1"), base: "nonsense\n", verdict: licence.VerdictUnmeasured, crashed: true},
		"no diff base":                       {head: lockfile("MIT:1"), base: lockfile("MIT:1"), noBase: true, verdict: licence.VerdictContext, crashed: true},
		"nothing introduced":                 {head: lockfile("GPL-3.0-only:2"), base: lockfile("GPL-3.0-only:1"), verdict: licence.VerdictPass},
		"a module locked for the first time": {head: lockfile("GPL-3.0-only:1"), verdict: licence.VerdictUnmeasured, crashed: true},
	} {
		t.Run(name, func(t *testing.T) {
			base := map[string]string{"app/build.gradle": ""}
			if tc.base != "" {
				base["app/gradle.lockfile"] = tc.base
			}
			root, baseSHA := licenceBaseRepo(t, base, map[string]string{"app/gradle.lockfile": tc.head})
			if tc.noBase {
				baseSHA = ""
			}
			got, asked := gateKotlin(t, root, baseSHA, licenceConfig(), map[string][]int{"app/gradle.lockfile": {1}}, "app")
			v := got[0]
			if !v.Gated || v.Err != nil || v.Comparison.Verdict != tc.verdict {
				t.Fatalf("verdict = %+v, want %q", v, tc.verdict)
			}
			var want []contract.Crash
			if tc.crashed {
				want = []contract.Crash{{Gate: licence.Gate, Component: "app"}}
			}
			if !slices.Equal(v.Crashes, want) {
				t.Errorf("crashes = %+v, want %+v", v.Crashes, want)
			}
			if tc.verdict == licence.VerdictFail {
				if len(v.Findings) != 1 {
					t.Fatalf("findings = %+v, want one", v.Findings)
				}
				f := v.Findings[0]
				if f.Row != "licence(app)" || f.Component != "app" || f.Path != "app/gradle.lockfile" || f.Line != 1 || f.Anchor != contract.AnchorLine {
					t.Errorf("finding = %+v, want it on the changed lockfile line", f)
				}
			} else if len(v.Findings) != 0 {
				t.Errorf("findings = %+v under %q", v.Findings, tc.verdict)
			}
			if len(asked) == 0 {
				t.Error("no POM was asked for under a policy")
			}
			if n := worktrees(t, root); n != 1 {
				t.Errorf("%d worktrees registered, want the repository's own", n)
			}
		})
	}
}

func TestKotlinComponentsShareOneMavenClient(t *testing.T) {
	files := map[string]string{"a/gradle.lockfile": lockfile("MIT:1", "down:1"), "b/gradle.lockfile": lockfile("MIT:1", "down:1")}
	root, _ := licenceBaseRepo(t, files, nil)
	got, asked := gateKotlin(t, root, "", licenceConfig(), nil, "a", "b")
	if want := []string{"MIT 1", "down 1"}; !slices.Equal(asked, want) {
		t.Errorf("asked for %q, want each once: %q", asked, want)
	}
	for _, v := range got {
		if v.Comparison.Verdict != licence.VerdictUnmeasured {
			t.Errorf("verdict = %+v, want unmeasured for both", v.Comparison)
		}
	}
}

func TestTheKotlinLicenceGateIsNotConfiguredWithoutAPolicy(t *testing.T) {
	files := map[string]string{"app/gradle.lockfile": lockfile("GPL-3.0-only:1")}
	root, baseSHA := licenceBaseRepo(t, nil, files)
	got, asked := gateKotlin(t, root, baseSHA, config.Default(), nil, "app")
	if v := got[0]; !v.Gated || v.Comparison.Verdict != licence.VerdictNotConfigured || len(v.Crashes) != 0 {
		t.Errorf("verdict = %+v, want not configured", v)
	}
	if len(asked) != 0 {
		t.Errorf("asked for %q, want nothing sent", asked)
	}
}

// The gate the scan runs is Kotlin's own, asked nothing here for want of a
// policy.
func TestGateLicencesGatesAKotlinComponent(t *testing.T) {
	root := t.TempDir()
	if v := gateOne(t, root, "", config.Default(), nil, licenceEntry(root, "app", ".", runner.Kotlin, executil.Env{})); !v.Gated {
		t.Errorf("verdict = %+v, want a gate", v)
	}
}
