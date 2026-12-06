package contract

import "testing"

// The run document is what anything automated reads, so its keys — a row's
// included — are a published contract rather than an incidental encoding of
// whatever the renderer happens to hold.
func TestTheRunDocumentBytes(t *testing.T) {
	doc := RunDocument{
		Command:    "scan",
		Verdict:    VerdictFail,
		Exit:       1,
		DurationMS: 42,
		Rows: []RunRow{
			{Status: StatusFail, Label: "biome(.)", Value: "failed", Detail: []string{"a finding"}, Log: ".lydite-reports/cli/test.log"},
			{Status: StatusContext, Label: "note"},
		},
		Findings: []Finding{{Gate: "biome", Component: "web", Path: "a.ts", Line: 3, Message: "use let", Site: "var x"}},
		Crashed:  []Crash{{Gate: "gosec", Component: "cli"}},
		Ruleset:  &Identity{Version: "v1.2.3", Hash: "sha256:abc"},
	}
	roundTrips(t, doc, `{
  "command": "scan",
  "verdict": "fail",
  "exit": 1,
  "duration_ms": 42,
  "rows": [
    {
      "status": "fail",
      "label": "biome(.)",
      "value": "failed",
      "detail": [
        "a finding"
      ],
      "log": ".lydite-reports/cli/test.log"
    },
    {
      "status": "context",
      "label": "note"
    }
  ],
  "findings": [
    {
      "gate": "biome",
      "component": "web",
      "path": "a.ts",
      "line": 3,
      "message": "use let",
      "site": "var x",
      "ordinal": 0
    }
  ],
  "crashed": [
    {
      "gate": "gosec",
      "component": "cli"
    }
  ],
  "ruleset": {
    "version": "v1.2.3",
    "hash": "sha256:abc"
  }
}`, indented)
}

// A run with no findings, crashes or ruleset carries none of those keys, so a
// consumer reads absence as "none" rather than as an empty value.
func TestTheRunDocumentOmitsWhatItDidNotRecord(t *testing.T) {
	roundTrips(t, RunDocument{Command: "scan", Verdict: VerdictPass, Rows: []RunRow{}}, `{
  "command": "scan",
  "verdict": "pass",
  "exit": 0,
  "duration_ms": 0,
  "rows": []
}`, indented)
}
