package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/spf13/cobra"

	"lydite/lydite/internal/ruleset"
	"lydite/lydite/internal/ui"
)

// rulesetRoot is a scan root whose ruleset identity resolves, returned with
// that identity.
func rulesetRoot(t *testing.T) (string, *ruleset.Identity) {
	t.Helper()
	root := t.TempDir()
	write(t, root, ".lydite/components.yml", "components:\n  - name: api\n    dir: api\n    runner: go-test\n")
	write(t, root, "api/.keep", "")
	id := rulesetIdentity(root, io.Discard)
	if id == nil {
		t.Fatal("the ruleset identity of the root did not resolve")
	}
	return root, id
}

// A report nothing has decided a ruleset for is stamped with the identity of
// the root it is saved under, and the saved document names it.
func TestSaveDocumentStampsAnUndecidedReport(t *testing.T) {
	root, id := rulesetRoot(t)
	rep := ui.NewReport("scan")
	saveDocument(root, rep)
	if !reflect.DeepEqual(rep.Ruleset(), id) {
		t.Errorf("report ruleset = %+v, want %+v", rep.Ruleset(), id)
	}
	doc, err := readDocument(documentPath(reportsDir(root), "scan"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc.Ruleset, id) {
		t.Errorf("saved ruleset = %+v, want %+v", doc.Ruleset, id)
	}
}

// A report whose ruleset is already decided keeps it, a nil one included: a
// fold names what its shards agree on, and the root it is saved under is not
// where that answer comes from.
func TestSaveDocumentKeepsADecidedRuleset(t *testing.T) {
	root, own := rulesetRoot(t)
	given := &ruleset.Identity{Version: "v9.9.9", Hash: "sha256:given"}
	if *given == *own {
		t.Fatal("the root computes the given identity, so the test cannot tell them apart")
	}
	for _, id := range []*ruleset.Identity{given, nil} {
		rep := ui.NewReport("test")
		rep.SetRuleset(id)
		saveDocument(root, rep)
		if !reflect.DeepEqual(rep.Ruleset(), id) {
			t.Errorf("report ruleset = %+v, want the decided %+v", rep.Ruleset(), id)
		}
		doc, err := readDocument(documentPath(reportsDir(root), "test"))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(doc.Ruleset, id) {
			t.Errorf("saved ruleset = %+v, want the decided %+v", doc.Ruleset, id)
		}
	}
}

// The identity is stamped before anything is written, so a report directory
// that cannot be created still leaves --json on stdout naming the ruleset.
func TestJSONOnStdoutNamesTheRulesetWhenTheReportDirectoryIsUnwritable(t *testing.T) {
	root, id := rulesetRoot(t)
	// A file where the directory belongs is one MkdirAll cannot create.
	if err := os.WriteFile(filepath.Join(root, ".lydite-reports"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := renderReport(cmd, ui.NewReport("scan"), root, true, true); err != nil {
		t.Fatalf("renderReport: %v", err)
	}
	var doc ui.Document
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout carried no document: %v\n%s", err, out.String())
	}
	if !reflect.DeepEqual(doc.Ruleset, id) {
		t.Errorf("stdout ruleset = %+v, want %+v", doc.Ruleset, id)
	}
	if _, err := os.Stat(documentPath(reportsDir(root), "scan")); err == nil {
		t.Error("a document was written into a report directory that cannot exist")
	}
}
