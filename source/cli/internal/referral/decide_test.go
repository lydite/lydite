package referral

import "testing"

func TestFingerprintIsOrderIndependent(t *testing.T) {
	uncoveredA := []string{"a.go", "b.go", "c.go"}
	uncoveredB := []string{"c.go", "a.go", "b.go"}
	dqA := []Disqualification{
		{Kind: "suppression", Path: "x.go", Evidence: "one"},
		{Kind: "coverage-decline", Path: "y.go", Evidence: "two"},
	}
	dqB := []Disqualification{
		{Kind: "coverage-decline", Path: "y.go", Evidence: "two"},
		{Kind: "suppression", Path: "x.go", Evidence: "one"},
	}

	got := Fingerprint(uncoveredA, dqA)
	want := Fingerprint(uncoveredB, dqB)
	if got != want {
		t.Fatalf("Fingerprint depended on input order: %q != %q", got, want)
	}
}

func TestFingerprintChangesWithAPath(t *testing.T) {
	f1 := Fingerprint([]string{"a.go", "b.go"}, nil)
	f2 := Fingerprint([]string{"a.go", "c.go"}, nil)
	if f1 == f2 {
		t.Fatalf("a changed uncovered path must change the fingerprint, both were %q", f1)
	}
}

func TestFingerprintChangesWithADisqualification(t *testing.T) {
	f1 := Fingerprint(nil, []Disqualification{{Kind: "suppression", Path: "x.go"}})
	f2 := Fingerprint(nil, []Disqualification{{Kind: "suppression", Path: "y.go"}})
	if f1 == f2 {
		t.Fatalf("a changed disqualification path must change the fingerprint, both were %q", f1)
	}

	f3 := Fingerprint(nil, []Disqualification{{Kind: "coverage-decline", Path: "x.go"}})
	if f1 == f3 {
		t.Fatalf("a changed disqualification kind must change the fingerprint, both were %q", f1)
	}
}

// The disqualification's Evidence text is not part of its identity — Kind
// and Path are, matching disqualify.go's own doc comment — so a change to
// Evidence alone must not move the fingerprint.
func TestFingerprintIgnoresDisqualificationEvidence(t *testing.T) {
	f1 := Fingerprint(nil, []Disqualification{{Kind: "suppression", Path: "x.go", Evidence: "first count"}})
	f2 := Fingerprint(nil, []Disqualification{{Kind: "suppression", Path: "x.go", Evidence: "second count"}})
	if f1 != f2 {
		t.Fatalf("Evidence alone must not change the fingerprint: %q != %q", f1, f2)
	}
}

// docs/adr/0053: a disqualifier-only referral must not read the same as a
// fully-exempt change, and must not read the same as a purely
// path-uncovered referral over the same paths — Uncovered alone is blind to
// exactly this case.
func TestFingerprintDistinguishesEmptyFromDisqualifierOnly(t *testing.T) {
	fullyExempt := Fingerprint(nil, nil)
	disqualifierOnly := Fingerprint(nil, []Disqualification{{Kind: "suppression", Path: "x.go"}})
	if fullyExempt == disqualifierOnly {
		t.Fatalf("a disqualifier-only referral must not fingerprint the same as a fully-exempt change")
	}

	pathUncoveredOnly := Fingerprint([]string{"x.go"}, nil)
	if disqualifierOnly == pathUncoveredOnly {
		t.Fatalf("a disqualifier-only referral must not fingerprint the same as a path-uncovered referral over the same path")
	}
	if fullyExempt == pathUncoveredOnly {
		t.Fatalf("a path-uncovered referral must not fingerprint the same as a fully-exempt change")
	}
}

// workflowBump is two workflows changed together, covered by one exemption.
func workflowBump() (Change, File) {
	ch := Change{Paths: []string{".github/workflows/a.yml", ".github/workflows/b.yml"}}
	file := File{Exemptions: []Exemption{{Name: "workflows", Paths: []string{".github/workflows/*.yml"}}}}
	return ch, file
}

// A workflow measured as a `uses:` bump alone does not trip the CI-workflow
// veto, and its yield is its own: a second workflow in the same change, not
// named in the evidence, keeps the veto and the change is referred.
func TestDecideYieldsTheWorkflowVetoOnlyForAUsesOnlyWorkflow(t *testing.T) {
	ch, file := workflowBump()

	got := Decide(ch, file, Evidence{UsesOnly: map[string]bool{".github/workflows/a.yml": true, ".github/workflows/b.yml": true}})
	if got.Referred || got.Exemption != "workflows" || len(got.Disqualifications) != 0 {
		t.Errorf("both uses-only: decision = %+v, want exempt with no disqualification", got)
	}

	got = Decide(ch, file, Evidence{UsesOnly: map[string]bool{".github/workflows/a.yml": true}})
	if !got.Referred || len(got.Disqualifications) != 1 || got.Disqualifications[0].Path != ".github/workflows/b.yml" {
		t.Errorf("a uses-only: decision = %+v, want b.yml alone vetoed", got)
	}

	got = Decide(ch, file, Evidence{})
	if !got.Referred || len(got.Disqualifications) != 2 {
		t.Errorf("no evidence: decision = %+v, want both workflows vetoed", got)
	}
}

// The yield removes the CI-workflow veto and nothing else: another
// disqualification on the same file still refers, and an uncovered workflow is
// still referred as uncovered.
func TestDecideYieldRemovesOnlyTheWorkflowVeto(t *testing.T) {
	ch := Change{
		Paths: []string{".github/workflows/a.yml"},
		Added: []DiffLine{{Path: ".github/workflows/a.yml", Text: "      - uses: actions/setup-go@v5.0.1 # nosemgrep"}},
	}
	ev := Evidence{UsesOnly: map[string]bool{".github/workflows/a.yml": true}}
	file := File{Exemptions: []Exemption{{Name: "workflows", Paths: []string{".github/workflows/*.yml"}}}}

	got := Decide(ch, file, ev)
	if !got.Referred || len(got.Disqualifications) != 1 || got.Disqualifications[0].Kind != "suppression added" {
		t.Errorf("decision = %+v, want the suppression alone kept", got)
	}

	got = Decide(Change{Paths: ch.Paths}, File{}, ev)
	if !got.Referred || got.Exemption != "" || len(got.Uncovered) != 1 || len(got.Disqualifications) != 0 {
		t.Errorf("decision = %+v, want referred as uncovered with no veto", got)
	}
}
