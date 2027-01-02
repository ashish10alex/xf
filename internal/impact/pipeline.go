package impact

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// PipelineStep describes one stage of how xf generated an impact report.
// Shared between xf web's interactive pipeline strip and xf impact --verbose.
type PipelineStep struct {
	ID         string   // "diff", "schema", "readers", "verdict"
	Number     int      // 1..4
	Title      string   // short stage name shown on the step tile
	Stat       string   // concise metric line shown on the step tile
	Heading    string   // expanded detail heading
	Badge      string   // short summary badge in the detail header
	BodyMD     string   // 1-2 sentence Markdown explanation
	Chips      []string // compact key/status facts
	NotCovered []string // explicit gaps/limits for this stage (e.g. Coverage.NotChecked / Limits)
	Tone       string   // "", "ok", "warn", "error", "muted"
}

// BuildPipeline builds the 4-stage explanation of how r and its full ledger l
// were generated. Pass the full (unfiltered) ledger before l.Attention() so
// counts always match the report summary.
func BuildPipeline(r *Report, l Ledger) []PipelineStep {
	if r == nil {
		return nil
	}
	if len(l.Rows) == 0 && r.Comparison == nil {
		return nil
	}

	pairedOld := map[string]bool{}
	for _, t := range r.AtRisk {
		if t.RenamedFrom != "" {
			pairedOld[t.RenamedFrom] = true
		}
	}
	for _, t := range r.Safe {
		if t.RenamedFrom != "" {
			pairedOld[t.RenamedFrom] = true
		}
	}
	for _, t := range r.New {
		if t.RenamedFrom != "" {
			pairedOld[t.RenamedFrom] = true
		}
	}
	for _, u := range r.Unchecked {
		if u.RenamedFrom != "" {
			pairedOld[u.RenamedFrom] = true
		}
	}

	// Step 1: Diff & compile.
	totalModels := len(l.Rows)
	var renames, newModels, deletedModels int
	for _, row := range l.Rows {
		switch row.Kind {
		case RowRenamed:
			renames++
		case RowNew:
			newModels++
		}
	}
	for _, t := range r.AtRisk {
		if t.Deleted && t.RenamedTo == "" {
			deletedModels++
		}
	}

	diffStat := fmt.Sprintf("%d %s touched", totalModels, pluralWord(totalModels, "model", "models"))
	if totalModels == 0 {
		diffStat = "0 models changed"
	}
	diffBadge := fmt.Sprintf("%d %s", totalModels, pluralWord(totalModels, "model", "models"))
	if renames > 0 {
		diffBadge += fmt.Sprintf(" · %d %s", renames, pluralWord(renames, "rename", "renames"))
	}

	var diffBody strings.Builder
	var diffChips []string
	if c := r.Comparison; c != nil {
		headDesc := "working tree"
		if strings.HasPrefix(c.HeadLabel, "pushed") {
			headDesc = c.HeadLabel
		}
		baseName := strings.TrimPrefix(c.BaseRef, "origin/")
		baseShort := shortSHA(c.MergeBase)
		if baseShort != "" {
			fmt.Fprintf(&diffBody, "Compiled the %s on `%s` and diffed against merge-base `%s` on `%s`.", headDesc, c.HeadRef, baseShort, baseName)
			diffChips = append(diffChips, "Head: "+headDesc, fmt.Sprintf("Base: %s (%s)", baseName, baseShort))
		} else {
			fmt.Fprintf(&diffBody, "Compiled the %s on `%s` and diffed against `%s`.", headDesc, c.HeadRef, baseName)
			diffChips = append(diffChips, "Head: "+headDesc, "Base: "+baseName)
		}
	}
	if totalModels == 0 {
		if diffBody.Len() > 0 {
			diffBody.WriteString(" ")
		}
		diffBody.WriteString("No table, view, or incremental table changed.")
	} else {
		if diffBody.Len() > 0 {
			diffBody.WriteString(" ")
		}
		var parts []string
		if renames > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", renames, pluralWord(renames, "rename", "renames")))
			diffChips = append(diffChips, fmt.Sprintf("%d %s", renames, pluralWord(renames, "rename", "renames")))
		}
		if newModels > 0 {
			parts = append(parts, fmt.Sprintf("%d new", newModels))
			diffChips = append(diffChips, fmt.Sprintf("%d new", newModels))
		}
		if deletedModels > 0 {
			parts = append(parts, fmt.Sprintf("%d deleted", deletedModels))
			diffChips = append(diffChips, fmt.Sprintf("%d deleted", deletedModels))
		}
		if len(parts) > 0 {
			fmt.Fprintf(&diffBody, "Found %d changed %s (%s).", totalModels, pluralWord(totalModels, "model", "models"), strings.Join(parts, ", "))
		} else {
			fmt.Fprintf(&diffBody, "Found %d changed %s.", totalModels, pluralWord(totalModels, "model", "models"))
		}
	}

	step1 := PipelineStep{
		ID:      "diff",
		Number:  1,
		Title:   "Diff & compile",
		Stat:    diffStat,
		Heading: "Step 1 · Diff & compile",
		Badge:   diffBadge,
		BodyMD:  diffBody.String(),
		Chips:   diffChips,
	}

	// Step 2: Dry-run / plan vs live prod schema.
	var compared, newSkipped, scripts, otherUnchecked int
	for _, t := range r.AtRisk {
		if !t.Deleted {
			compared++
		}
	}
	compared += len(r.Safe)
	for _, t := range r.New {
		if t.Exists || t.FromOld {
			compared++
		} else {
			newSkipped++
		}
	}
	for _, u := range r.Unchecked {
		if u.RenamedTo != "" && pairedOld[u.Table] {
			continue
		}
		if u.Reason == "operation: a dry run of a script has no schema" {
			scripts++
		} else {
			otherUnchecked++
		}
	}
	sqlFallback := len(PartiallyChecked(r))

	// Unique logical models that had dropped/retyped columns or deletions.
	lookupSet := map[string]bool{}
	for _, t := range r.AtRisk {
		key := t.Table
		if t.RenamedFrom != "" {
			key = t.RenamedFrom
		}
		lookupSet[key] = true
	}
	lookupModels := len(lookupSet)

	schemaTitle := "Dry-run vs prod"
	if r.Unset != "" {
		schemaTitle = "Dry-run vs default"
	} else if r.Warehouse != nil {
		schemaTitle = "Plan vs prod"
	}

	var statParts []string
	if compared > 0 {
		statParts = append(statParts, fmt.Sprintf("%d diffed", compared))
	}
	if scripts > 0 {
		statParts = append(statParts, fmt.Sprintf("%d %s", scripts, pluralWord(scripts, "script", "scripts")))
	}
	if otherUnchecked > 0 {
		statParts = append(statParts, fmt.Sprintf("%d not checked", otherUnchecked))
	}
	if newSkipped > 0 {
		statParts = append(statParts, fmt.Sprintf("%d new", newSkipped))
	}
	if deletedModels > 0 && compared == 0 {
		statParts = append(statParts, fmt.Sprintf("%d deleted", deletedModels))
	}
	if len(statParts) == 0 {
		statParts = append(statParts, "nothing to diff")
	}
	schemaStat := strings.Join(statParts, " · ")

	var schemaBadge string
	skippedTotal := scripts + otherUnchecked + newSkipped
	switch {
	case compared == 0 && skippedTotal == 0 && deletedModels == 0:
		schemaBadge = "skipped"
	case skippedTotal > 0:
		schemaBadge = fmt.Sprintf("%d compared · %d skipped", compared, skippedTotal)
	default:
		schemaBadge = fmt.Sprintf("%d compared", compared)
	}

	targetDesc := "live prod tables"
	if r.Unset != "" {
		targetDesc = fmt.Sprintf("default target tables (`%s` is unset)", r.Unset)
	}
	if len(r.Against) > 0 {
		targetDesc += " in " + codeList(r.Against)
	} else if r.Warehouse == nil {
		targetDesc += " in BigQuery"
	}

	var schemaBody strings.Builder
	var schemaChips []string
	switch {
	case compared == 0 && deletedModels == 0 && skippedTotal == 0:
		schemaBody.WriteString("No changed models needed a schema comparison.")
	case r.Warehouse != nil:
		fmt.Fprintf(&schemaBody, "Planned changed models on %s and compared their output columns against %s.", r.Warehouse.Name, targetDesc)
	default:
		fmt.Fprintf(&schemaBody, "Ran free BigQuery dry-runs (nothing executed) and compared each model's output columns against %s.", targetDesc)
	}
	if scripts > 0 {
		fmt.Fprintf(&schemaBody, " %d operation %s skipped because a dry run of a script returns no schema.", scripts, pluralWord(scripts, "script was", "scripts were"))
	}
	if otherUnchecked > 0 {
		fmt.Fprintf(&schemaBody, " %d %s could not be compared (dry-run or schema error).", otherUnchecked, pluralWord(otherUnchecked, "model", "models"))
	}
	if newSkipped > 0 {
		fmt.Fprintf(&schemaBody, " %d new %s no table in the warehouse yet, so nothing can break.", newSkipped, pluralWord(newSkipped, "model has", "models have"))
	}
	if sqlFallback > 0 {
		fmt.Fprintf(&schemaBody, " %d %s fell back to static SQL SELECT parsing after dry-run denial (types not checked).", sqlFallback, pluralWord(sqlFallback, "model", "models"))
	}

	if len(r.Against) > 0 {
		label := "Prod tables: "
		if r.Unset != "" {
			label = "Default targets: "
		}
		schemaChips = append(schemaChips, label+strings.Join(r.Against, ", "))
	}
	if r.DryRunIn != "" && !slices.Contains(r.Against, r.DryRunIn) {
		schemaChips = append(schemaChips, "Dry-run in: "+r.DryRunIn)
	}
	if r.BilledIn != "" && r.BilledIn != r.DryRunIn {
		schemaChips = append(schemaChips, "Billed in: "+r.BilledIn)
	}
	if r.Warehouse == nil && compared > 0 {
		schemaChips = append(schemaChips, "Dry-run: 0 B billed")
	}
	if lookupModels > 0 {
		schemaChips = append(schemaChips, fmt.Sprintf("%d %s with drops/retypes", lookupModels, pluralWord(lookupModels, "model", "models")))
	} else if compared > 0 {
		schemaChips = append(schemaChips, "0 breaking column changes")
	}
	if scripts > 0 {
		schemaChips = append(schemaChips, fmt.Sprintf("%d %s skipped", scripts, pluralWord(scripts, "script", "scripts")))
	}
	if sqlFallback > 0 {
		schemaChips = append(schemaChips, fmt.Sprintf("%d SQL SELECT fallback", sqlFallback))
	}

	schemaTone := ""
	if otherUnchecked > 0 || sqlFallback > 0 || r.Unset != "" {
		schemaTone = "warn"
	}

	step2 := PipelineStep{
		ID:      "schema",
		Number:  2,
		Title:   schemaTitle,
		Stat:    schemaStat,
		Heading: "Step 2 · " + schemaTitle,
		Badge:   schemaBadge,
		BodyMD:  schemaBody.String(),
		Chips:   schemaChips,
		Tone:    schemaTone,
	}

	// Step 3: Reader lookup (powered by Report.Coverage).
	externalReaders, tableReaders := countReaderKinds(r)
	var readerChips []string
	var activeSources int
	var notCovered []string
	readerTone := ""

	if cov := r.Coverage; cov != nil {
		if cov.Lineage != nil {
			name := lineageSourceLabel(cov.Lineage.Source)
			chip := fmt.Sprintf("%s: %s", name, cov.Lineage.Status)
			if cov.Lineage.Status == "ok" && lookupModels > 0 {
				chip = fmt.Sprintf("%s: %d %s", name, tableReaders, pluralWord(tableReaders, "reader", "readers"))
			}
			readerChips = append(readerChips, chip)
			if cov.Lineage.Status != "skipped" {
				activeSources++
			}
			if cov.Lineage.Status == "failed" || cov.Lineage.Status == "partial" {
				readerTone = "warn"
			}
		}
		if cov.QueryHistory != nil {
			qhLabel := "Query history"
			if cov.QueryHistory.Days > 0 {
				qhLabel = fmt.Sprintf("Query history %dd", cov.QueryHistory.Days)
			}
			chip := fmt.Sprintf("%s: %s", qhLabel, cov.QueryHistory.Status)
			if cov.QueryHistory.Status == "ok" && lookupModels > 0 {
				chip = fmt.Sprintf("%s: %d external", qhLabel, externalReaders)
			}
			readerChips = append(readerChips, chip)
			if cov.QueryHistory.Status != "off" && cov.QueryHistory.Status != "skipped" {
				activeSources++
			}
			if cov.QueryHistory.Status == "failed" || cov.QueryHistory.Status == "partial" {
				readerTone = "warn"
			}
		}
		if cov.Views != nil {
			readerChips = append(readerChips, fmt.Sprintf("BQ views: %s", cov.Views.Status))
			if cov.Views.Status != "off" && cov.Views.Status != "skipped" {
				activeSources++
			}
			if cov.Views.Status == "failed" || cov.Views.Status == "partial" {
				readerTone = "warn"
			}
		}
		if cov.CompiledLineage != nil && cov.CompiledLineage.Status != "skipped" {
			readerChips = append(readerChips, fmt.Sprintf("%s lineage: %s", cov.CompiledLineage.Source, cov.CompiledLineage.Status))
			activeSources++
			if cov.CompiledLineage.Status == "failed" || cov.CompiledLineage.Status == "partial" {
				readerTone = "warn"
			}
		}
		if cov.ProjectReaders != nil && lookupModels > 0 {
			activeSources++
			if n := cov.ProjectReaders.FromLineage; n > 0 {
				readerChips = append(readerChips, "Repo readers from lineage: "+strconv.Itoa(n))
			}
			if cov.ProjectReaders.Candidates > 0 {
				readerChips = append(readerChips, fmt.Sprintf("Repo dry-run verify: %d/%d", cov.ProjectReaders.Verified, cov.ProjectReaders.Candidates))
			} else if cov.ProjectReaders.FromLineage == 0 {
				readerChips = append(readerChips, "Repo DAG: checked")
			}
		}
		if cov.Lineage != nil && cov.Lineage.Source == "dataplex" && cov.Lineage.Status != "skipped" {
			readerChips = append(readerChips, "Dataplex lag: ~2 h")
		}
		notCovered = append(notCovered, cov.NotChecked...)
		notCovered = append(notCovered, cov.Limits...)
	} else if lookupModels > 0 {
		if r.Warehouse != nil && r.Warehouse.Lineage != "" {
			readerChips = append(readerChips, r.Warehouse.Lineage, "Repo DAG")
			activeSources = 2
		} else {
			readerChips = append(readerChips, "Dataplex 30d", "Repo DAG", "Dataplex lag: ~2 h")
			activeSources = 2
		}
		if externalReaders > 0 {
			readerChips = append(readerChips, fmt.Sprintf("Query history: %d external", externalReaders))
			activeSources++
		}
	}

	var readerStat, readerBadge, readerBody string
	if lookupModels == 0 {
		readerStat = "Skipped · no drops"
		readerBadge = "skipped"
		readerBody = "No model dropped, retyped, or deleted a column or table, so downstream reader lookups were skipped."
		readerTone = "muted"
	} else {
		if activeSources > 0 {
			readerStat = fmt.Sprintf("%d %s · %d %s", lookupModels, pluralWord(lookupModels, "model", "models"), activeSources, pluralWord(activeSources, "source", "sources"))
		} else {
			readerStat = fmt.Sprintf("%d %s · %d %s", lookupModels, pluralWord(lookupModels, "model", "models"), l.ReadersTotal, pluralWord(l.ReadersTotal, "reader", "readers"))
		}
		readerBadge = fmt.Sprintf("%d %s checked · %d %s", lookupModels, pluralWord(lookupModels, "model", "models"), l.ReadersTotal, pluralWord(l.ReadersTotal, "reader", "readers"))
		var rb strings.Builder
		fmt.Fprintf(&rb, "Only models that drop, retype, rename, or delete a table query downstream readers. Checked %d %s and found %d %s",
			lookupModels, pluralWord(lookupModels, "model", "models"), l.ReadersTotal, pluralWord(l.ReadersTotal, "reader", "readers"))
		if externalReaders > 0 && tableReaders > 0 {
			fmt.Fprintf(&rb, " (%d table/view, %d external `SELECT`)", tableReaders, externalReaders)
		} else if externalReaders > 0 {
			fmt.Fprintf(&rb, " (%d external `SELECT` via query history)", externalReaders)
		}
		rb.WriteString(".")
		readerBody = rb.String()
	}

	step3 := PipelineStep{
		ID:         "readers",
		Number:     3,
		Title:      "Reader lookup",
		Stat:       readerStat,
		Heading:    "Step 3 · Reader lookup (breaking models only)",
		Badge:      readerBadge,
		BodyMD:     readerBody,
		Chips:      readerChips,
		NotCovered: notCovered,
		Tone:       readerTone,
	}

	// Step 4: Classify risk.
	counts := map[string]int{}
	for _, row := range l.Rows {
		class, label := rowStyle(row)
		key := class
		if label == "Not checked" {
			key = "notChecked"
		}
		counts[key]++
	}
	order := []struct {
		key  string
		stat string
		chip string
	}{
		{"fix", "fix", "Fix"},
		{"review", "review", "Review"},
		{"unknown", "unknown", "Unknown"},
		{"notChecked", "not checked", "Not checked"},
		{"low", "low", "Low"},
		{"renamed", "renamed", "Renamed"},
		{"new", "new", "New"},
		{"ok", "ok", "OK"},
	}
	var verdictStatParts, verdictChips []string
	for _, o := range order {
		if n := counts[o.key]; n > 0 {
			verdictStatParts = append(verdictStatParts, fmt.Sprintf("%d %s", n, o.stat))
			verdictChips = append(verdictChips, fmt.Sprintf("%d %s", n, o.chip))
		}
	}
	if len(verdictStatParts) == 0 {
		stat := "all clear"
		if r.NoChanges != "" {
			stat = "nothing to check"
		}
		verdictStatParts = append(verdictStatParts, stat)
	}
	verdictStat := strings.Join(verdictStatParts[:min(len(verdictStatParts), 3)], " · ")

	verdict := ledgerVerdict(r, l)
	var verdictBadge, verdictBody, verdictTone string
	switch verdict {
	case "fix":
		verdictBadge = "Fix before merging"
		verdictTone = "error"
		verdictBody = "Marked **Fix** because a downstream table, view, or incremental run still depends on a dropped column or deleted table."
	case "review":
		verdictBadge = "Review recommended"
		verdictTone = "warn"
		verdictBody = "Marked **Review** because a read column changed type or an external `SELECT` query read an affected table (downstream table writers would trigger **Fix**)."
	case "unknown":
		verdictBadge = "Incomplete check"
		verdictTone = "warn"
		verdictBody = "Marked **Unknown** because at least one model or its downstream readers could not be fully checked."
	case "none":
		verdictBadge = "Nothing to check"
		verdictTone = "muted"
		verdictBody = r.NoChanges
	default:
		verdictBadge = "All clear"
		verdictTone = "ok"
		verdictBody = "Marked **OK** because every checked model kept its existing columns or only changed columns nothing reads."
	}
	if hasOnBaseChanges(r) {
		verdictChips = append(verdictChips, "Base-branch changes excluded")
	}

	step4 := PipelineStep{
		ID:      "verdict",
		Number:  4,
		Title:   "Classify risk",
		Stat:    verdictStat,
		Heading: "Step 4 · Risk classification",
		Badge:   verdictBadge,
		BodyMD:  verdictBody,
		Chips:   verdictChips,
		Tone:    verdictTone,
	}

	return []PipelineStep{step1, step2, step3, step4}
}

func ledgerVerdict(r *Report, l Ledger) string {
	if r.NoChanges != "" && len(l.Rows) == 0 {
		return "none"
	}
	v := "ok"
	if l.HasVerdict {
		v = map[Severity]string{
			SeverityCritical: "fix",
			SeverityWarning:  "review",
			SeverityUnknown:  "unknown",
			SeverityLow:      "ok",
		}[l.Verdict]
	}
	if (v == "ok" || v == "") && (l.NoneChecked || len(UncheckedFailures(r)) > 0 || len(PartiallyChecked(r)) > 0) {
		v = "unknown"
	}
	return cmp.Or(v, "ok")
}

func countReaderKinds(r *Report) (external, table int) {
	seenExt := map[string]bool{}
	seenTbl := map[string]bool{}
	record := func(rd Reader) {
		if rd.Consumer != nil {
			seenExt[rd.Table] = true
		} else {
			seenTbl[rd.Table] = true
		}
	}
	for _, t := range r.AtRisk {
		for _, rd := range t.Readers {
			record(rd)
		}
		for _, c := range t.Columns {
			for _, rd := range c.Readers {
				record(rd)
			}
		}
	}
	return len(seenExt), len(seenTbl)
}

func hasOnBaseChanges(r *Report) bool {
	for _, t := range r.AtRisk {
		for _, c := range t.Columns {
			if c.Change.OnBase {
				return true
			}
		}
	}
	return false
}

func lineageSourceLabel(src string) string {
	switch src {
	case "dataplex":
		return "Dataplex 30d"
	case "unity_catalog":
		return "Unity Catalog"
	case "account_usage":
		return "Snowflake lineage"
	default:
		return cmp.Or(src, "Lineage")
	}
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}
