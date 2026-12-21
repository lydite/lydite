// Package reportflow declares the flow that writes a report: reading the run
// documents already on disk, locating the checkout's branch and base, reading
// their history off the local lydite branch, rendering the page and
// report.json, and writing both.
//
// It is a straight line: five stages, none conditioned on another's output.
// Nothing in it runs a gate or touches the network.
package reportflow

import (
	"io"
	"time"

	"lydite/lydite/internal/flow"
	reportstages "lydite/lydite/internal/stages/report"
)

// Name is the flow's name, which every error it raises for a stage carries.
const Name = "report"

// The keys of the flow.Inputs the flow is run with. Params.Inputs supplies
// every one of them.
const (
	// InputDir is the checkout the report describes.
	InputDir = "Dir"
	// InputReports is the reports directories the run's documents are read
	// from.
	InputReports = "Reports"
	// InputOut is the directory the page and report.json are written into.
	InputOut = "Out"
	// InputAt is when the report was taken.
	InputAt = "At"
	// InputRepository is the repository the report describes, as owner/name.
	InputRepository = "Repository"
	// InputHead is the commit the report was taken at.
	InputHead = "Head"
	// InputBundle is the page the data is injected into.
	InputBundle = "Bundle"
	// InputReader reads the run's documents.
	InputReader = "Reader"
	// InputDiagnostics receives the warnings a stage writes as they arise.
	InputDiagnostics = "Diagnostics"
)

// The names of the flow's stages, in the order they run.
const (
	StageReadRun     = "read-run"
	StageLocate      = "locate"
	StageReadHistory = "read-history"
	StageRender      = "render"
	StageWrite       = "write"
)

// Params is what one report is written with.
type Params struct {
	Dir         string
	Reports     []string
	Out         string
	At          time.Time
	Repository  string
	Head        string
	Bundle      []byte
	Reader      reportstages.RunReader
	Diagnostics io.Writer
}

// Inputs are p as the flow is run with them.
func (p Params) Inputs() flow.Inputs {
	return flow.Inputs{
		InputDir:         p.Dir,
		InputReports:     p.Reports,
		InputOut:         p.Out,
		InputAt:          p.At,
		InputRepository:  p.Repository,
		InputHead:        p.Head,
		InputBundle:      p.Bundle,
		InputReader:      p.Reader,
		InputDiagnostics: p.Diagnostics,
	}
}

// New builds the flow.
//
// read-run, locate and read-history never fail: every absence they meet is a
// state the page renders. render fails only for a bundle it cannot inject
// into, and write only when a file cannot be written, which are the two ways
// a report is not written at all.
func New() (*flow.Flow, error) {
	return flow.New(Name).
		Stage(StageReadRun, reportstages.ReadRun).
		With("Reader", flow.FromInput(InputReader)).
		With("Reports", flow.FromInput(InputReports)).
		With("Diagnostics", flow.FromInput(InputDiagnostics)).
		Stage(StageLocate, reportstages.Locate).
		With("Dir", flow.FromInput(InputDir)).
		Stage(StageReadHistory, reportstages.ReadHistory).
		With("Dir", flow.FromInput(InputDir)).
		With("Branch", flow.FromStage(StageLocate, "Branch")).
		With("Base", flow.FromStage(StageLocate, "Base")).
		With("BaseCommit", flow.FromStage(StageLocate, "BaseCommit")).
		Stage(StageRender, reportstages.Render).
		With("At", flow.FromInput(InputAt)).
		With("Repository", flow.FromInput(InputRepository)).
		With("Head", flow.FromInput(InputHead)).
		With("Bundle", flow.FromInput(InputBundle)).
		With("Commit", flow.FromStage(StageLocate, "Commit")).
		With("Branch", flow.FromStage(StageLocate, "Branch")).
		With("Base", flow.FromStage(StageLocate, "Base")).
		With("Documents", flow.FromStage(StageReadRun, "Documents")).
		With("Measurements", flow.FromStage(StageReadRun, "Measurements")).
		With("Mutants", flow.FromStage(StageReadRun, "Mutants")).
		With("Read", flow.FromStage(StageReadRun, "Read")).
		With("Missing", flow.FromStage(StageReadRun, "Missing")).
		With("Branches", flow.FromStage(StageReadHistory, "Branches")).
		With("Comparison", flow.FromStage(StageReadHistory, "Comparison")).
		Stage(StageWrite, reportstages.Write).
		With("Out", flow.FromInput(InputOut)).
		With("Page", flow.FromStage(StageRender, "Page")).
		With("Report", flow.FromStage(StageRender, "Report")).
		Build()
}
