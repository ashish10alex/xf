package lsp

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ashish10alex/xf/internal/deferral"
	"github.com/ashish10alex/xf/internal/diagnose"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/navigate"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// Diagnostics come from two places: every compile's errors, for any file,
// and dry runs of the files the editor has open, after each compile and when
// a file is opened. A newer compile cancels the dry runs of the last one.

const (
	// dryRunTimeout bounds one file's dry runs.
	dryRunTimeout = 20 * time.Second
	// checkModelTimeout bounds an explicit on-demand warehouse check
	// (Databricks/Snowflake may start a stopped warehouse).
	checkModelTimeout = 2 * time.Minute
	// maxParallelFiles bounds the files being dry-run at once.
	maxParallelFiles = 2
	// cmdCheckModel is the workspace/executeCommand name that checks a
	// Databricks or Snowflake model on demand.
	cmdCheckModel = "xf.checkModel"
)

// fileDiagnostics are what the server last reported for a file.
type fileDiagnostics struct {
	compile, dryRun []diagnose.Diagnostic
}

// diagState is guarded by server.diagMu.
type diagState struct {
	files map[string]*fileDiagnostics
	// open is the set of files the editor has open.
	open map[string]bool
	// compileErrors are the files the latest compile failed on; they aren't
	// dry-run, since their compiled SQL is stale.
	compileErrors map[string]bool
	// round is the latest dry-run round; its cancel stops it.
	round       context.Context
	cancelRound context.CancelFunc
}

// afterCompile reports a compile's errors and starts dry-running the open
// files with the current graph.
func (s *server) afterCompile(ctx context.Context, st engine.State) {
	tool := "dataform"
	if s.dbt {
		tool = "dbt"
	}
	byFile := diagnose.Compile(s.root, tool, st.Errors, os.ReadFile)
	// Warnings go with the compile's diagnostics, but don't stop a file
	// being dry-run.
	var warns map[string][]diagnose.Diagnostic
	if !s.dbt && st.Err == nil && !st.Stale && !st.Partial {
		warns = diagnose.Warnings(s.root, tool, diagnose.SkippedGraphs(os.DirFS(s.root), st.Graph), os.ReadFile)
	}

	s.diagMu.Lock()
	var changed []string
	for file, fd := range s.diag.files {
		if len(fd.compile) > 0 && byFile[file] == nil && warns[file] == nil {
			fd.compile = nil
			changed = append(changed, file)
		}
	}
	s.diag.compileErrors = map[string]bool{}
	for file, ds := range byFile {
		s.diag.compileErrors[file] = true
		s.fileDiag(file).compile = append(ds, warns[file]...)
		changed = append(changed, file)
	}
	for file, ds := range warns {
		if byFile[file] == nil {
			s.fileDiag(file).compile = ds
			changed = append(changed, file)
		}
	}
	if s.diag.cancelRound != nil {
		s.diag.cancelRound()
	}
	s.diag.round, s.diag.cancelRound = context.WithCancel(ctx)
	round := s.diag.round
	onDemand := st.Graph != nil && isOnDemandWarehouse(st.Graph.Warehouse)
	var toDryRun []string
	for file := range s.diag.open {
		if onDemand {
			if fd := s.diag.files[file]; fd != nil && len(fd.dryRun) > 0 {
				fd.dryRun = nil // stale after recompile; user can re-run xf.checkModel
				changed = append(changed, file)
			}
			continue
		}
		if !s.diag.compileErrors[file] {
			toDryRun = append(toDryRun, file)
		} else if fd := s.diag.files[file]; fd != nil && len(fd.dryRun) > 0 {
			fd.dryRun = nil // stale: the file no longer compiles
			changed = append(changed, file)
		}
	}
	s.diagMu.Unlock()

	for _, file := range changed {
		s.publish(file)
	}
	slices.Sort(toDryRun)
	go func() {
		sem := make(chan struct{}, maxParallelFiles)
		for _, file := range toDryRun {
			sem <- struct{}{}
			go func() {
				defer func() { <-sem }()
				s.dryRun(round, file)
			}()
		}
	}()
}

// opened starts tracking a file the editor opened and dry-runs it.
func (s *server) opened(path string) {
	s.diagMu.Lock()
	s.diag.open[path] = true
	round, skip := s.diag.round, s.diag.compileErrors[path]
	s.diagMu.Unlock()
	if round != nil && !skip {
		go s.dryRun(round, path)
	}
}

// closed stops dry-running a file and drops its dry-run diagnostics.
func (s *server) closed(path string) {
	s.diagMu.Lock()
	delete(s.diag.open, path)
	fd := s.diag.files[path]
	hadDryRun := fd != nil && len(fd.dryRun) > 0
	if fd != nil {
		fd.dryRun = nil
	}
	s.diagMu.Unlock()
	if hadDryRun {
		s.publish(path)
	}
}

// dryRun dry-runs one file's actions as they are on disk (which is what was
// compiled), through the engine's cache, and reports the results unless
// round has been superseded.
func (s *server) dryRun(round context.Context, file string) {
	g := s.currentGraph()
	// Databricks and Snowflake checks bill a SQL/virtual warehouse, so they
	// run only when asked (xf.checkModel or xf web), never automatically on
	// open or save (ADR 0042, ADR 0044).
	if s.cfg.DryRun == nil || g == nil || isOnDemandWarehouse(g.Warehouse) || !isProjectFile(s.root, file, s.dbt) {
		return
	}
	src, err := os.ReadFile(file)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(round, dryRunTimeout)
	defer cancel()
	dfr := s.deferralOf(ctx, g, file)
	run := func(ctx context.Context, a *project.Action, query string) (*warehouse.Check, error) {
		project, location := g.DryRunTarget(a)
		if dfr != nil {
			query = deferral.Rewrite(query, dfr.For(a).Entries)
		}
		res, err := s.engine().DryRun(ctx, project, location, query)
		if err != nil && dfr != nil {
			s.deniedProd(ctx, dfr, err)
		}
		return res, err
	}
	opts := project.DryRunOptions{DisablePreOps: !s.dbt && s.cfg.DisableDryRunPreOps != nil && s.cfg.DisableDryRunPreOps(s.root)}
	ds := diagnose.DryRunFileWith(ctx, navigate.Project{Root: s.root, Graph: g, Dbt: s.dbt}, file, src, opts, run)

	s.diagMu.Lock()
	if round.Err() != nil || !s.diag.open[file] {
		s.diagMu.Unlock()
		return
	}
	s.fileDiag(file).dryRun = ds
	s.diagMu.Unlock()
	s.publish(file)
}

// isProjectFile reports whether file is in the project and holds actions to
// dry-run: a sqlx or js file, or a dbt project's sql.
func isProjectFile(root, file string, dbt bool) bool {
	rel, err := filepath.Rel(root, file)
	if err != nil || strings.HasPrefix(rel, "..") {
		return false
	}
	if dbt {
		return strings.HasSuffix(file, ".sql")
	}
	return strings.HasSuffix(file, ".sqlx") || strings.HasSuffix(file, ".js")
}

// fileDiag returns the file's entry, making it. Call with diagMu held.
func (s *server) fileDiag(file string) *fileDiagnostics {
	fd := s.diag.files[file]
	if fd == nil {
		fd = &fileDiagnostics{}
		s.diag.files[file] = fd
	}
	return fd
}

// publish sends everything known about a file, which clears it when that is
// nothing.
func (s *server) publish(file string) {
	s.diagMu.Lock()
	var ds []diagnose.Diagnostic
	if fd := s.diag.files[file]; fd != nil {
		ds = append(append(ds, fd.compile...), fd.dryRun...)
	}
	s.diagMu.Unlock()

	src, _ := os.ReadFile(file) // positions are in the text that was compiled
	out := make([]Diagnostic, 0, len(ds))
	for _, d := range ds {
		line := lineAt(src, d.Line)
		r := Range{
			Start: Position{Line: d.Line, Character: character(line, d.Start, s.utf16)},
			End:   Position{Line: d.Line, Character: character(line, d.End, s.utf16)},
		}
		pd := Diagnostic{Range: r, Severity: severityError, Source: d.Source, Message: d.Message}
		switch d.Severity {
		case diagnose.Hint:
			pd.Severity = severityHint
		case diagnose.Warning:
			pd.Severity = severityWarning
		}
		if d.Fix != "" {
			pd.Data = &DiagnosticData{Fix: d.Fix}
		}
		out = append(out, pd)
	}
	if err := s.conn.notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{URI: pathURI(file), Diagnostics: out}); err != nil {
		s.log.Printf("publish diagnostics: %v", err)
	}
}

// codeActions offers BigQuery's "Did you mean X?" as a quick fix for each
// diagnostic that carries one, plus an explicit on-demand "Check model on
// Databricks/Snowflake" source action for compiled SQL models on on-demand
// warehouses.
func (s *server) codeActions(p CodeActionParams) []CodeAction {
	out := codeActions(p)
	if s.cfg.TablesFor == nil {
		return out
	}
	path := uriPath(p.TextDocument.URI)
	g := s.currentGraph()
	if path == "" || g == nil || !isOnDemandWarehouse(g.Warehouse) || !isProjectFile(s.root, path, s.dbt) {
		return out
	}
	rel, err := filepath.Rel(s.root, path)
	if err != nil {
		return out
	}
	hasCheckable := false
	for _, a := range g.ActionsInFile(filepath.ToSlash(rel)) {
		if a.SQL == project.SQLCompiled && len(a.DryRunQueries()) > 0 {
			hasCheckable = true
			break
		}
	}
	if !hasCheckable {
		return out
	}
	ts := s.cfg.TablesFor(s.root, g)
	if ts == nil || ts.Check == nil {
		return out
	}
	title := "Check model on " + cmp.Or(ts.Warehouse, ts.Name)
	out = append(out, CodeAction{
		Title: title,
		Kind:  "source",
		Command: &Command{
			Title:     title,
			Command:   cmdCheckModel,
			Arguments: []any{p.TextDocument.URI},
		},
	})
	return out
}

// checkModel runs an explicit on-demand warehouse check (DESCRIBE QUERY /
// EXPLAIN on Databricks, LIMIT 0 on Snowflake) for the compiled model(s) in
// uri and publishes diagnostics mapped back to source lines.
func (s *server) checkModel(ctx context.Context, uri string) error {
	path := uriPath(uri)
	if path == "" {
		return errors.New("invalid file URI")
	}
	s.awaitFirstCompile(ctx)
	g := s.currentGraph()
	if g == nil {
		return errors.New("the project has not compiled yet")
	}
	if !isOnDemandWarehouse(g.Warehouse) {
		return errors.New("on-demand check is only needed for Databricks and Snowflake projects")
	}
	if s.cfg.TablesFor == nil {
		return errors.New("no warehouse check is configured")
	}
	ts := s.cfg.TablesFor(s.root, g)
	if ts == nil || ts.Check == nil {
		return errors.New("no warehouse check is configured")
	}
	if !isProjectFile(s.root, path, s.dbt) {
		return errors.New("not a SQL model in this project")
	}
	s.diagMu.Lock()
	hasCompileErr := s.diag.compileErrors[path]
	round := s.diag.round
	wasOpen := s.diag.open[path]
	s.diagMu.Unlock()
	if hasCompileErr {
		return errors.New("fix compile errors before checking on the warehouse")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	parentCtx := ctx
	if round != nil {
		parentCtx = round
	}
	checkCtx, cancel := context.WithTimeout(parentCtx, checkModelTimeout)
	defer cancel()
	run := func(ctx context.Context, a *project.Action, query string) (*warehouse.Check, error) {
		proj, loc := g.DryRunTarget(a)
		return ts.Check(ctx, proj, loc, query)
	}
	ds := diagnose.DryRunFile(checkCtx, navigate.Project{Root: s.root, Graph: g, Dbt: s.dbt}, path, src, run)
	if errors.Is(checkCtx.Err(), context.Canceled) {
		return errors.New("check superseded by a recompile")
	}
	if len(ds) == 0 {
		return errors.New("nothing to check in this file")
	}
	s.diagMu.Lock()
	if round != s.diag.round {
		s.diagMu.Unlock()
		return errors.New("check superseded by a recompile")
	}
	if wasOpen && !s.diag.open[path] {
		s.diagMu.Unlock()
		return nil
	}
	s.fileDiag(path).dryRun = ds
	s.diagMu.Unlock()
	s.publish(path)
	return nil
}

func isOnDemandWarehouse(wh string) bool {
	return wh == project.Databricks || wh == project.Snowflake
}

func codeActions(p CodeActionParams) []CodeAction {
	out := []CodeAction{}
	for _, d := range p.Context.Diagnostics {
		if d.Data == nil || d.Data.Fix == "" {
			continue
		}
		out = append(out, CodeAction{
			Title:       "Replace with " + d.Data.Fix,
			Kind:        "quickfix",
			Diagnostics: []Diagnostic{d},
			IsPreferred: true,
			Edit: &WorkspaceEdit{Changes: map[string][]TextEdit{
				p.TextDocument.URI: {{Range: d.Range, NewText: d.Data.Fix}},
			}},
		})
	}
	return out
}

// completion answers textDocument/completion.
func (s *server) completion(path string, text []byte, pos Position) CompletionList {
	list := CompletionList{Items: []CompletionItem{}}
	off := byteOffset(text, pos, s.utf16)
	for _, c := range navigate.Completions(navigate.Project{Root: s.root, Graph: s.currentGraph(), Dbt: s.dbt}, path, text, off) {
		kind := completionKindReference
		switch c.Kind {
		case navigate.CompletionTag:
			kind = completionKindKeyword
		case navigate.CompletionMacro:
			kind = completionKindFunction
		case navigate.CompletionConfigKey:
			kind = completionKindProperty
		case navigate.CompletionConfigValue:
			kind = completionKindEnumMember
		}
		list.Items = append(list.Items, CompletionItem{
			Label:      c.Label,
			Kind:       kind,
			Detail:     c.Detail,
			FilterText: c.FilterText,
			TextEdit:   &TextEdit{Range: Range{Start: positionAt(text, c.Start, s.utf16), End: pos}, NewText: c.InsertText},
		})
	}
	return list
}

// deferrer is an engine that defers to prod (ADR 0031): the shared one.
type deferrer interface {
	Deferral(ctx context.Context, req engine.DeferralRequest) (*engine.DeferralResult, error)
	DeferUnreadable(ctx context.Context, ts []project.Target) (bool, error)
}

// deferralOf is what defer to prod reads from prod for the actions of file,
// when it is on; nil when it is off or can't be worked out, and the file
// is dry run as compiled.
func (s *server) deferralOf(ctx context.Context, g *project.Graph, file string) *deferral.Deferral {
	eng := s.engine()
	d, ok := eng.(deferrer)
	if !ok || !eng.State().Defer {
		return nil
	}
	rel, err := filepath.Rel(s.root, file)
	if err != nil {
		return nil
	}
	var ids []project.ActionID
	for _, a := range g.ActionsInFile(filepath.ToSlash(rel)) {
		ids = append(ids, a.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	res, err := d.Deferral(ctx, engine.DeferralRequest{Actions: ids})
	if err != nil {
		s.log.Printf("defer to prod is not applied to %s: %v", rel, err)
		return nil
	}
	return res.Deferral
}

// deniedProd tells the engine of prod tables a deferred dry run may not
// read, so the next one reads them from dev.
func (s *server) deniedProd(ctx context.Context, dfr *deferral.Deferral, err error) {
	d, ok := s.engine().(deferrer)
	if !ok {
		return
	}
	if denied := dfr.Denied(err.Error()); len(denied) > 0 {
		if _, err := d.DeferUnreadable(ctx, denied); err != nil {
			s.log.Printf("defer to prod: %v", err)
		}
	}
}
