package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.vipengele.org/cli/spec"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/flow"
	testflow "lydite/lydite/internal/flows/test"
	"lydite/lydite/internal/gitstate"
	"lydite/lydite/internal/ruleset"
	"lydite/lydite/internal/runner"
	shardstages "lydite/lydite/internal/stages/shards"
	teststages "lydite/lydite/internal/stages/test"
	"lydite/lydite/internal/ui"
)

// newMergeCmd folds the documents a matrix of shards wrote into one.
//
// Every shard reports exactly the components it was responsible for, so every
// declared component appears exactly once across them. That is what makes "did
// a shard die" a question about the declaration and the documents, needing no
// third input to answer — and it is why a gap is a failure here rather than an
// `unmeasured` row: an unmeasured row does not vote, so a run whose runner died
// would publish `"verdict": "pass"` over a repository it half tested.
//
// It is also the only thing that computes coverage(repo) and patch(repo). Both
// sum every component's counts, and both refuse to compare unless the baseline
// covers every component in the figure, so a shard holding two of four
// components would answer about its own two under a label about the repository.
//
// It touches no network. The shards' measurements carry each component's
// counts, its patch part and the baseline entry it was gated against, so the
// composition needs neither the lydite branch nor a merge-base.
func newMergeCmd() *spec.Command {
	dir := spec.StringFlag("dir", "root directory whose "+component.FileName+" applies", spec.Default("."))
	reports := spec.StringSliceFlag("reports", "a "+runner.ReportDir+" directory one shard wrote; repeatable")
	return &spec.Command{
		Name:    "merge",
		Summary: "Fold a matrix of shards' test reports into one",
		Description: `Fold the ` + documentName("test") + ` documents one or more shards wrote into a single
report, and compute the figures no shard can: coverage over the repository, and
patch coverage over the repository.

Each --reports directory is a ` + runner.ReportDir + ` directory a lydite test run wrote.
Nothing from the repository is executed and nothing is fetched: the declaration
says which components a complete run covers, and the shards' own measurements
carry everything the composition needs.`,
		Flags: []spec.Flag{dir, reports},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			if len(reports.Get(inv)) == 0 {
				return errors.New("no report directories: pass --reports <dir>, once per directory")
			}
			asJSON := inv.Output.JSON()
			streamDiagnostics(asJSON)
			root := dir.Get(inv)
			rep, err := mergeTestShards(ctx, root, reports.Get(inv))
			if err != nil {
				return err
			}
			return renderReport(inv.Env.Stdout, rep, root, asJSON, inv.Output.Color(spec.Stdout))
		},
	}
}

// testWholeTreeRows are the gates `lydite test` computes over the whole tree,
// which every shard therefore answers identically.
var testWholeTreeRows = []string{"orphans", "watch", "select"}

// mergeTestShards runs the fold's flow over the shards' report directories
// and builds the folded report from what it read.
func mergeTestShards(ctx context.Context, dir string, reports []string) (*ui.Report, error) {
	merge, err := testflow.NewMerge()
	if err != nil {
		return nil, err
	}
	// Kept rather than handed over: the flow learns only whether each shard's
	// measurements were read, and the documents themselves stay here, where
	// the composition reaches into them.
	reader := &shardMeasurements{}
	r, err := merge.Run(ctx, testflow.MergeParams{
		Dir:     dir,
		Reports: reports,
		Reader:  reader,
	}.Inputs())
	if err != nil {
		return nil, testMergeError(err)
	}
	loaded, err := flow.Output[teststages.LoadMergeComponentsOut](r, testflow.StageLoadMergeComponents)
	if err != nil {
		return nil, err
	}
	// A fold over no component cannot say a shard died: completeness is a
	// question about the declaration, and an empty one answers every question
	// with yes. `plan` refuses the same state for the same reason, and `scan`
	// refuses it rather than emitting a row.
	if !loaded.Declared {
		return nil, errors.New("no components declared in " + component.FileName +
			"\n       there is nothing to fold, and a fold over no component cannot report a shard that died")
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return nil, err
	}
	read := testMergeRead{docs: reader.docs}
	if read.shards, err = flow.Output[shardstages.ReadShardsOut](r, testflow.StageReadShards); err != nil {
		return nil, err
	}
	if read.measured, err = flow.Output[teststages.ReadShardMeasurementsOut](r, testflow.StageReadShardMeasurements); err != nil {
		return nil, err
	}
	rep := ui.NewReport("test")
	addMergedTestRows(rep, loaded.File, cfg, read)
	return rep, nil
}

// testMergeError is a run's failure as this command reports it: the stage's
// own error, not the flow's framing of it. A declaration that will not load
// reads word for word as the loader said.
func testMergeError(err error) error {
	var failed *flow.StageError
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
}

// testMergeRead is what the fold's flow read out of the shards, and the
// measurements documents read beside their reports, keyed by directory.
type testMergeRead struct {
	shards   shardstages.ReadShardsOut
	measured teststages.ReadShardMeasurementsOut
	docs     map[string]contract.Measurements
}

// measuredShard is the hook shardInputs gives each shard's row: the
// measurements read beside its report, or what became of reading them.
//
// A shard run with --no-coverage writes no measurements at all, which is a run
// that gated nothing rather than a run that went missing. A file that is there
// and will not parse is neither, and is named: treated as absent it would leave
// that shard's components composing nothing while the row still read `pass`.
func measuredShard(m teststages.ShardMeasurements, docs map[string]contract.Measurements, in *shardInput, row *ui.Row) {
	switch {
	case m.Read:
		in.measured = docs[m.Dir]
	case m.Err != nil:
		row.Status = contract.StatusFail
		row.Value += ", measurements not readable"
		row.Detail = []string{m.Err.Error()}
	}
}

// addMergedTestRows builds the folded report.
func addMergedTestRows(rep *ui.Report, decl component.File, cfg config.Config, read testMergeRead) {
	// Keyed by directory, which is what shardInputs hands the hook: a shard's
	// measurements are read from the directory its report was, so a directory
	// named twice reads the same both times.
	measured := map[string]teststages.ShardMeasurements{}
	for _, m := range read.measured.Shards {
		measured[m.Dir] = m
	}
	inputs := shardInputs(rep, "test", read.shards.Shards, func(dir string, in *shardInput, row *ui.Row) {
		measuredShard(measured[dir], read.docs, in, row)
	})

	problems := wholeTreeRows(rep, inputs, testWholeTreeRows)
	if row, ok := foldedScheduleRow(inputs); ok {
		rep.Add(row)
	}
	problems = append(problems, suiteRows(rep, decl, inputs, testLabel,
		func(name string) ui.Row { return noSuiteTestRow("test", name) })...)
	// The same rule the suite rows follow, because it is the same shape: every
	// component takes exactly one flaky row from the shard responsible for it,
	// whether or not that run was asked to gate. A component with none is a
	// shard whose job died.
	//
	// Its problems say which gate they are about. A dead shard takes both of a
	// component's rows with it, and two identical lines under `shards` read as
	// the fold repeating itself rather than as two rows gone.
	for _, problem := range suiteRows(rep, decl, inputs, flakyLabel, noSuiteFlakyRow) {
		problems = append(problems, "flaky: "+problem)
	}
	// Whether the shards measured coverage at all, which is whether a
	// component declaring no suite takes coverage rows: a single run emits
	// them only when it instruments, and a fold over runs that did not must
	// not hold rows no shard of it would have.
	instrumented := anyCoverageRow(inputs, decl)
	for _, c := range decl.Components {
		if declaresNoSuite(c) {
			if instrumented {
				noSuiteCoverageRows(rep, c.Name, cfg.Coverage.Floor)
			}
			continue
		}
		for _, label := range []string{"coverage(" + c.Name + ")", "patch(" + c.Name + ")", "crap(" + c.Name + ")", "floor(" + c.Name + ")"} {
			for _, row := range rowsFor(inputs, label) {
				rep.Add(row)
			}
		}
	}

	folded := foldMeasured(rep, decl, inputs)
	if !folded.measured && folded.why == "" && unreadableMeasurements(read.measured.Shards) {
		folded.why = "the shards' " + measurementsName + " could not be read"
	}
	rep.SetRuleset(testShardsRuleset(inputs))
	switch {
	case folded.measured && folded.gated:
		composedRows(rep, folded.ms, folded.carried, folded.baseline, folded.parts, folded.doc.PatchFiles, cfg)
	case folded.measured:
		// The shards measured and compared nothing — the shape a run takes
		// where HEAD is its own merge-base. A gated row here would publish a
		// verdict the run it folds refused to reach, against a baseline no
		// shard was held to.
		rep.Add(ungatedComposedRow(repoLabel("coverage"), folded.ms, folded.carried, everything))
	case instrumented && folded.why == "":
		// The shards measured and wrote no measurements, which is what a run
		// that was never asked to gate does. A figure over the repository is
		// composed from counts rather than from rendered rows, so it cannot be
		// recovered here — and a fold that silently lost the row a single
		// process publishes is indistinguishable from a repository nobody
		// measured.
		rep.Add(unmeasuredRow(repoLabel("coverage"),
			"the shards wrote no "+measurementsName+", so there are no counts to compose — each shard writes one when --gate-coverage reaches a baseline"))
	case instrumented:
		// The shards wrote measurements that did not compose, so the row names
		// why: the fold's refusal, or a document that would not read.
		rep.Add(unmeasuredRow(repoLabel("coverage"), folded.why+" — there are no counts to compose"))
	}
	// The figure over the repository, whether or not the shards gated: it is
	// the two ledger scalars summed and it compares nothing, so a run that
	// read no baseline still has one to publish. A fold that holds no
	// measurement at all still emits the row, because `crapSummaryRow`answers
	// `unmeasured` for a repository lydite could have scored and produced
	// nothing for — and a row that simply vanished would be indistinguishable
	// from a repository with no Go in it.
	if row, ok := crapSummaryRow(folded.scorable, folded.crapScores, folded.crapCarried); ok {
		rep.Add(row)
	}
	switch row, ok := floorSummaryRow(folded.floorMs, cfg.Coverage.Floor); {
	case ok:
		rep.Add(row)
	case cfg.Coverage.Floor > 0 && !folded.measured:
		// A floor is configured and the shards wrote no counts to hold
		// anything to. A shard emits no summary — the count is over the whole
		// declaration — so without this the merged report is byte-identical to
		// one where the floor is off, which is a gate that did not run reading
		// as one that did.
		rep.Add(unmeasuredRow("floor", fmt.Sprintf(
			"%s, so the %.1f%% floor was applied to no component",
			folded.notComposed(), cfg.Coverage.Floor)))
	}
	if folded.measured {
		rep.Add(recordRow(decl, folded.doc))
	}

	carryUnhandled(rep, inputs, func(label string) bool { return foldedRow(label, decl) })
	shardsRow(rep, decl, inputs, problems)
}

// testShardsRuleset is the ruleset every shard's report and every shard's
// measurements name, and nil when any of them names none or two disagree.
//
// Each shard's measurements are agreed one by one rather than through their
// fold, so a set of measurements that does not fold still withdraws the claim
// that one ruleset measured them all. The report is always given the answer,
// nil included: a fold names what its shards agree on, never what the
// checkout it runs in would compute.
func testShardsRuleset(inputs []shardInput) *contract.Identity {
	var ids []*contract.Identity
	for _, in := range inputs {
		if !in.read {
			continue
		}
		ids = append(ids, in.doc.Ruleset)
		if in.measured.Tree != "" {
			ids = append(ids, in.measured.Ruleset)
		}
	}
	return ruleset.Agree(ids...)
}

// suiteRows is componentRows over the declaration, with every component that
// declares no suite taking the row its declaration gives it instead.
//
// No shard runs such a component — `test plan` places it in no shard — so it
// is neither a component a dead shard lost nor one the fold may look for in
// the shards' documents. Its row comes from the declaration exactly once, the
// way the fold's scorable count does, and a shard that reported it anyway
// (a run naming it with --component) is not read: foldedRow claims its labels,
// so its copy is neither carried nor counted twice.
func suiteRows(rep *ui.Report, decl component.File, inputs []shardInput, label func(string) string, noSuite func(string) ui.Row) []string {
	var problems []string
	for _, c := range decl.Components {
		if declaresNoSuite(c) {
			rep.Add(noSuite(c.Name))
			continue
		}
		one := component.File{Components: []component.Component{c}}
		problems = append(problems, componentRows(rep, one, inputs, label)...)
	}
	return problems
}

// foldedRow names every label the fold produces itself, so unhandledLabels can
// tell a row it replaced from one it has never seen.
func foldedRow(label string, decl component.File) bool {
	switch label {
	case "schedule", "shards", "record", repoLabel("coverage"), repoLabel("patch"), "crap", "floor":
		return true
	}
	for _, l := range testWholeTreeRows {
		if label == l {
			return true
		}
	}
	if strings.HasPrefix(label, "read(") {
		return true
	}
	for _, c := range decl.Components {
		if label == testLabel(c.Name) || label == flakyLabel(c.Name) || label == "coverage("+c.Name+")" ||
			label == "patch("+c.Name+")" || label == "crap("+c.Name+")" || label == "floor("+c.Name+")" {
			return true
		}
	}
	return false
}

// composition is every shard's measurements as the values the repository-wide
// figures are computed from: one measurement per declared component, which of
// them were carried forward rather than measured, the baseline each was gated
// against, and each one's patch part.
type composition struct {
	doc      contract.Measurements
	ms       []measurement
	carried  map[string]bool
	baseline gitstate.Baseline
	parts    []patchPart
	// scorable is how many declared components CRAP could apply to, and
	// crapScores what the shards scored for them. Scalars rather than
	// measurements, because a shard's document carries the two numbers and not
	// the functions behind them — a report's rows carry rendered prose, and
	// the figure over the repository is a sum of counts.
	scorable int
	// crapScores is what the shards scored and crapCarried what they carried
	// forward, kept apart for the reason coverage keeps `carried` apart: the
	// figure counts both, and says how many of itself this run measured.
	crapScores  []contract.CRAPEntry
	crapCarried []contract.CRAPEntry
	// floorMs is ms with every carried entry back to unmeasured, which is
	// what the shards themselves held the floor against: a carried number
	// describes the base tree, and the component whose baseline it came from
	// ran nowhere in this matrix. Counted as measured it would fail a floor
	// no shard could have emitted a row for, and floorSummaryRow suppresses
	// the summary when anything is below — so the merged report would carry
	// no floor row at all with a floor configured and a component under it.
	floorMs []measurement
	// measured is false when no shard wrote any measurement at all — a matrix
	// run with --no-coverage — in which case there is no figure to compose and
	// a row saying 0.0% would be a measurement of nothing.
	measured bool
	// why is what kept the shards' measurements from composing when they wrote
	// some: the fold's refusal, or a document that would not read. Empty when no
	// shard wrote a document, which notComposed says on its own.
	why string
	// gated says the shards compared what they measured against a baseline.
	// Without that the figure is composed and shown, never gated: a run where
	// HEAD is its own merge-base measures every component and holds none of
	// them to anything. It is the shards' own statement rather than an
	// inference from an entry carrying a baseline, because a first adoption
	// gates every component against nothing and is still a gated run.
	gated bool
}

// notComposed says why no figure was composed from what the shards wrote: the
// reason kept in why, or, when no shard wrote a document, that none did.
func (c composition) notComposed() string {
	if c.why != "" {
		return c.why
	}
	return "the shards wrote no " + measurementsName
}

// unreadableMeasurements reports whether any shard's measurements file was there
// and would not read, which is a different failure from one that was never
// written.
func unreadableMeasurements(shards []teststages.ShardMeasurements) bool {
	for _, m := range shards {
		if m.Err != nil {
			return true
		}
	}
	return false
}

// foldMeasured builds that composition, padding every declared component the
// shards said nothing about so a figure counts the declaration rather than
// whatever happened to be measured.
func foldMeasured(rep *ui.Report, decl component.File, inputs []shardInput) composition {
	out := composition{carried: map[string]bool{}, baseline: gitstate.Baseline{}}
	var docs []contract.Measurements
	for _, in := range inputs {
		if in.measured.Tree != "" {
			docs = append(docs, in.measured)
		}
	}
	// Counted before the documents are, because it is a property of the
	// declaration rather than of what the shards managed to write: a fold that
	// lost every measurement still has to say the repository had components it
	// could have scored, the way the coverage and floor rows do below.
	for _, c := range decl.Components {
		if scorableLang(langOf(c)) {
			out.scorable++
		}
	}
	if len(docs) == 0 {
		return out
	}
	folded, err := foldMeasurements(docs)
	if err != nil {
		rep.Add(ui.Row{Status: contract.StatusFail, Label: "record",
			Value: "not folded", Detail: []string{err.Error()}})
		out.why = "the shards' " + measurementsName + " were not folded: " + err.Error()
		return out
	}
	for _, c := range decl.Components {
		e, ok := folded.Components[c.Name]
		if !ok && declaresNoSuite(c) {
			m := unmeasurableComponent(c, noSuiteReason)
			out.ms = append(out.ms, m)
			out.floorMs = append(out.floorMs, m)
			continue
		}
		if !ok {
			m := unmeasuredComponent(c, "no shard's measurements hold this component")
			m.Unmeasurable = unmeasurableByDeclaration(c)
			out.ms = append(out.ms, m)
			out.floorMs = append(out.floorMs, m)
			continue
		}
		m := asMeasurement(e, c)
		out.ms = append(out.ms, m)
		if e.Carried {
			out.carried[c.Name] = true
			m = unmeasuredComponent(c, "the component was not selected for this run")
		}
		out.floorMs = append(out.floorMs, m)
		if e.Base != nil {
			out.baseline[c.Name] = *e.Base
		}
		if p, ok := patchPartOf(e, c.Name); ok {
			out.parts = append(out.parts, p)
		}
		if e.CRAP != nil {
			if e.Carried {
				out.crapCarried = append(out.crapCarried, *e.CRAP)
			} else {
				out.crapScores = append(out.crapScores, *e.CRAP)
			}
		}
	}
	out.doc, out.measured, out.gated = folded, true, folded.Gated
	return out
}

// recordRow says what `lydite test record` has to land, recomputed from the
// fold rather than collapsed from the shards' own rows: each of those counts
// only its own components, so three shards would publish three different
// numbers under one label.
//
// It holds the fold against the declaration, which is the one thing a fold can
// answer definitively and a single shard cannot. Announcing a recording that
// `record` then refuses is the untruth every row in this file is arranged to
// avoid, and the predicate is `missingFromRecord` — the same one `record`
// itself applies, so the two cannot give different answers.
//
// It records nothing. `record` reads the same --reports directories and folds
// them again, because it runs in a job with a token that can push and this one
// does not.
func recordRow(decl component.File, folded contract.Measurements) ui.Row {
	if len(folded.Components) == 0 {
		return ui.Row{Status: contract.StatusUnmeasured, Label: "record",
			Value: "nothing to record", Detail: []string{folded.Reason}}
	}
	if gap, blocked := missingFromRecord(decl, folded); blocked {
		return ui.Row{Status: contract.StatusUnmeasured, Label: "record",
			Value: fmt.Sprintf("not recordable — %s has no entry, and a baseline missing a component gates on nothing", gap),
			Detail: []string{
				"`lydite test record` refuses this fold; the next change against this tree measures it instead",
			}}
	}
	return ui.Row{Status: contract.StatusContext, Label: "record",
		Value: fmt.Sprintf("%d of %d component(s) ready for %s — `lydite test record` lands it",
			len(folded.Components), recordable(decl), shortSHA(folded.Tree))}
}

// anyCoverageRow reports whether any shard measured a component's coverage.
//
// It separates a matrix run with --no-coverage, which measured nothing and
// wants no row saying so, from one that measured without gating, which lost the
// figure over the repository and has to say that it did.
func anyCoverageRow(inputs []shardInput, decl component.File) bool {
	for _, c := range decl.Components {
		if len(rowsFor(inputs, "coverage("+c.Name+")")) > 0 {
			return true
		}
	}
	return false
}
