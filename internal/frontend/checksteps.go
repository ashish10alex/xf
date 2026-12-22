package frontend

import (
	"strings"

	"github.com/ashish10alex/xf/internal/config"
)

// CheckStep is how a phase of a check reads as a step in the list the
// terminal and xf web show while it runs: what it does, and a hint of why.
// Phases with the same label are one step.
type CheckStep struct {
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
}

// FindingPhase, with the branch compared with after it, is the phase before
// a check reports any: xf serve compiles the branch without saying how far
// it got.
const FindingPhase = "Working out the changed actions against "

// FetchingPhase is xf web fetching origin before a check.
const FetchingPhase = "Fetching origin"

var (
	compareStep  = CheckStep{"Compare models with live tables", "free dry runs: nothing is executed or billed"}
	readersStep  = CheckStep{"Look up who reads what changed", "downstream tables and queries that use the changed columns"}
	headCostStep = CheckStep{"Dry run the branch's queries", "free: nothing is executed or billed"}
	baseCostStep = CheckStep{"Dry run them as they were before", "to show what the branch adds"}
)

// ImpactAhead and CostAhead are the labels of the steps every column impact
// check, and every query cost check that dry runs, has: a check shows them
// before it gets there.
var (
	ImpactAhead = []string{compareStep.Label, readersStep.Label}
	CostAhead   = []string{headCostStep.Label, baseCostStep.Label}
)

// findingStep words the phases before either check's own.
func findingStep(phase string) (CheckStep, bool) {
	if branch, ok := strings.CutPrefix(phase, FindingPhase); ok {
		return CheckStep{"Find what changed against " + branch, "compiling your branch and the commit it started from"}, true
	}
	switch phase {
	case FetchingPhase:
		return CheckStep{"Fetch origin", "to compare with the branch as it is now"}, true
	case "Compiling with " + config.KeyDevCompilerOptions:
		return CheckStep{"Compile with " + config.KeyDevCompilerOptions, "to recognise dev runs of your models"}, true
	case "Compiling with " + config.KeyProdCompilerOptions, "Compiling with " + config.KeyDbtProdTarget:
		return CheckStep{"Compile with " + strings.TrimPrefix(phase, "Compiling with "), "to find the prod table of each model"}, true
	}
	return CheckStep{Label: phase}, false
}

// ImpactStep words a phase of impact.Progress; one it doesn't know is
// shown as it came.
func ImpactStep(phase string) CheckStep {
	if w, ok := findingStep(phase); ok {
		return w
	}
	switch phase {
	case "Dry running":
		return compareStep
	case "Checking on the SQL warehouse (it starts if stopped)":
		return CheckStep{compareStep.Label, "on the SQL warehouse, which starts if it is stopped"}
	case "Looking up readers":
		return readersStep
	case "Dry running readers":
		return CheckStep{"Dry run those readers", "to see which ones really break"}
	}
	return CheckStep{Label: phase}
}

// CostStep words a phase of cost.Progress likewise.
func CostStep(phase string) CheckStep {
	if w, ok := findingStep(phase); ok {
		return w
	}
	switch phase {
	case "Dry running":
		return headCostStep
	case "Compiling the merge-base":
		return CheckStep{"Compile the merge-base", "the commit your branch started from"}
	case "Dry running the merge-base":
		return baseCostStep
	}
	if source, ok := strings.CutPrefix(phase, "Reading "); ok {
		return CheckStep{"Read " + source, "for the last run of each changed model"}
	}
	return CheckStep{Label: phase}
}
