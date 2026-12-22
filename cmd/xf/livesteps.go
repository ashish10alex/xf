package main

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"

	"github.com/ashish10alex/xf/internal/config"
)

// findingPhase is the phase before a check reports any: xf serve compiles
// the branch without saying how far it got.
const findingPhase = "Working out the changed actions against "

// The groups a check's steps are listed in: rootGroup is what comes before
// the checks, or the whole of xf impact or xf cost, which has only one.
const (
	rootGroup   = ""
	impactGroup = "Column impact"
	costGroup   = "Query cost"
)

// stepWords is how a phase reads as a step in the list: what it does, and
// a hint of why, shown while it runs. Phases of a group with the same label
// are one step.
type stepWords struct{ label, hint string }

var (
	compareStep  = stepWords{"Compare models with live tables", "free dry runs: nothing is executed or billed"}
	readersStep  = stepWords{"Look up who reads what changed", "downstream tables and queries that use the changed columns"}
	headCostStep = stepWords{"Dry run the branch's queries", "free: nothing is executed or billed"}
	baseCostStep = stepWords{"Dry run them as they were before", "to show what the branch adds"}
)

// The steps every check has.
var (
	impactAhead = []string{compareStep.label, readersStep.label}
	costAhead   = []string{headCostStep.label, baseCostStep.label}
)

// findingStep words findingPhase, and a compile with a setting's options.
func findingStep(phase string) (stepWords, bool) {
	if branch, ok := strings.CutPrefix(phase, findingPhase); ok {
		return stepWords{"Find what changed against " + branch, "compiling your branch and the commit it started from"}, true
	}
	switch phase {
	case "Compiling with " + config.KeyDevCompilerOptions:
		return stepWords{"Compile with " + config.KeyDevCompilerOptions, "to recognise dev runs of your models"}, true
	case "Compiling with " + config.KeyProdCompilerOptions, "Compiling with " + config.KeyDbtProdTarget:
		return stepWords{"Compile with " + strings.TrimPrefix(phase, "Compiling with "), "to find the prod table of each model"}, true
	}
	return stepWords{label: phase}, false
}

// impactStep words a phase of impact.Progress; one it doesn't know is
// shown as it came.
func impactStep(phase string) stepWords {
	if w, ok := findingStep(phase); ok {
		return w
	}
	switch phase {
	case "Dry running":
		return compareStep
	case "Checking on the SQL warehouse (it starts if stopped)":
		return stepWords{compareStep.label, "on the SQL warehouse, which starts if it is stopped"}
	case "Looking up readers":
		return readersStep
	case "Dry running readers":
		return stepWords{"Dry run those readers", "to see which ones really break"}
	}
	return stepWords{label: phase}
}

// costStep words a phase of cost.Progress likewise.
func costStep(phase string) stepWords {
	if w, ok := findingStep(phase); ok {
		return w
	}
	switch phase {
	case "Dry running":
		return headCostStep
	case "Compiling the merge-base":
		return stepWords{"Compile the merge-base", "the commit your branch started from"}
	case "Dry running the merge-base":
		return baseCostStep
	}
	if source, ok := strings.CutPrefix(phase, "Reading "); ok {
		return stepWords{"Read " + source, "for the last run of each changed model"}
	}
	return stepWords{label: phase}
}

// checkProgress is told how far each group of a check got, until done.
type checkProgress interface {
	step(group, phase string, done, total int)
	// finish ends a group, whose check was made or not.
	finish(group string, ok bool)
	done()
}

// newCheckProgress shows a check's progress on f: a live list of the steps
// of groups on a terminal, else a line per phase, so CI logs stay short.
func newCheckProgress(f *os.File, color bool, groups ...stepGroup) checkProgress {
	if !isLiveTerminal(f) {
		p := newProgressPrinter(f)
		p.terminal = false // $TERM may be dumb
		return phaseLines{p}
	}
	l := &liveSteps{w: f, color: color, now: time.Now, groups: groups, size: func() (int, int) {
		w, h, err := term.GetSize(f.Fd())
		if err != nil {
			return 0, 0
		}
		return w, h
	}}
	l.animate()
	return l
}

// isLiveTerminal says someone is watching f, a terminal that can be redrawn:
// some CI runners give a job a terminal too.
func isLiveTerminal(f *os.File) bool {
	return term.IsTerminal(f.Fd()) && os.Getenv("TERM") != "dumb" && os.Getenv("CI") == ""
}

// terminalWidth is how many columns f has, 0 when it isn't a terminal.
func terminalWidth(f *os.File) int {
	w, _, err := term.GetSize(f.Fd())
	if err != nil {
		return 0
	}
	return w
}

// phaseLines is a progressPrinter as a checkProgress.
type phaseLines struct{ *progressPrinter }

func (p phaseLines) step(group, phase string, done, total int) {
	if total > 0 {
		phase = fmt.Sprintf("%s %d/%d", phase, done, total)
	}
	if group != rootGroup {
		phase = group + ": " + phase
	}
	p.say(phase)
}

func (p phaseLines) finish(string, bool) {}

type liveStep struct {
	stepWords
	done, total int
	began, over time.Time // over is zero while it runs
	failed      bool
}

// stepGroup is a check's steps, under its name when it has one. words
// words its phases, and ahead are the labels of the steps known to come.
type stepGroup struct {
	name  string
	words func(phase string) stepWords
	ahead []string

	steps []liveStep
	ended bool
}

// end ends the step of g that is running, if one is.
func (g *stepGroup) end(now time.Time, failed bool) {
	if n := len(g.steps); n > 0 && g.steps[n-1].over.IsZero() {
		g.steps[n-1].over, g.steps[n-1].failed = now, failed
	}
}

// liveSteps draws a check's steps on a terminal and redraws them in place:
// those finished with the time they took, those running (one a group) with
// a spinner, a bar once it can be counted and a hint, and those known to
// come. done takes them all away, so only the report is left.
type liveSteps struct {
	w     io.Writer
	color bool
	now   func() time.Time
	size  func() (width, height int) // 0 when not known

	mu      sync.Mutex
	groups  []stepGroup
	drawn   int // lines on the screen
	frame   int
	ended   bool
	stop    chan struct{}
	stopped chan struct{}
}

const (
	spinner   = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
	spinEvery = 100 * time.Millisecond
	barCells  = 20
)

// animate redraws the steps until done.
func (l *liveSteps) animate() {
	l.stop, l.stopped = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(l.stopped)
		tick := time.NewTicker(spinEvery)
		defer tick.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-tick.C:
				l.mu.Lock()
				l.frame++
				l.draw()
				l.mu.Unlock()
			}
		}
	}()
}

func (l *liveSteps) group(name string) *stepGroup {
	for i := range l.groups {
		if l.groups[i].name == name {
			return &l.groups[i]
		}
	}
	return nil
}

func (l *liveSteps) step(group, phase string, done, total int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	g := l.group(group)
	if l.ended || g == nil || g.ended {
		return
	}
	words, now := g.words(phase), l.now()
	i := slices.IndexFunc(g.steps, func(s liveStep) bool { return s.label == words.label })
	if i < 0 {
		g.end(now, false)
		if root := l.group(rootGroup); root != nil {
			root.end(now, false) // the groups start once it is through
		}
		i = len(g.steps)
		g.steps = append(g.steps, liveStep{stepWords: words, began: now})
	}
	// Models are checked side by side, so a lower count may come late.
	g.steps[i].done, g.steps[i].total = max(g.steps[i].done, done), total
	l.draw()
}

func (l *liveSteps) finish(group string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if g := l.group(group); g != nil {
		g.end(l.now(), !ok)
		g.ended = true
		l.draw()
	}
}

func (l *liveSteps) done() {
	l.mu.Lock()
	if l.ended {
		l.mu.Unlock()
		return
	}
	l.ended = true
	if l.drawn > 0 {
		_, _ = io.WriteString(l.w, l.top()+"\x1b[J")
		l.drawn = 0
	}
	l.mu.Unlock()
	if l.stop != nil {
		close(l.stop)
		<-l.stopped
	}
}

// top moves the cursor to the start of the first line drawn.
func (l *liveSteps) top() string {
	if l.drawn > 1 {
		return fmt.Sprintf("\r\x1b[%dA", l.drawn-1)
	}
	return "\r"
}

// draw writes the steps over those drawn before, in one write so they
// don't flicker. Call it with l.mu held.
func (l *liveSteps) draw() {
	if l.ended {
		return
	}
	lines := l.lines()
	// The cursor can't go back above the top of the screen.
	if _, h := l.size(); h > 1 && len(lines) > h-1 {
		lines = lines[len(lines)-(h-1):]
	}
	_, _ = io.WriteString(l.w, l.top()+strings.Join(lines, "\x1b[K\n")+"\x1b[J")
	l.drawn = len(lines)
}

// lines are the steps as they stand, none wider than the terminal: a line
// that wrapped would throw off the next redraw.
func (l *liveSteps) lines() []string {
	labelW := 0
	ahead := make([][]string, len(l.groups))
	for i, g := range l.groups {
		for _, label := range g.ahead {
			if !g.ended && !slices.ContainsFunc(g.steps, func(s liveStep) bool { return s.label == label }) {
				ahead[i] = append(ahead[i], label)
				labelW = max(labelW, utf8.RuneCountInString(label))
			}
		}
		for _, s := range g.steps {
			labelW = max(labelW, utf8.RuneCountInString(s.label))
		}
	}
	// One column is kept free: some terminals wrap on the last.
	width, _ := l.size()
	room := cmp.Or(width, 80) - 1
	const tail = 18 // "  123/123  10m 04s"
	bar := room >= 2+labelW+2+barCells+tail
	labelW = max(min(labelW, room-2-tail), 1)

	var out []string
	add := func(mark, markStyle, label, labelStyle, rest string) {
		label = clip(label, labelW)
		pad := ""
		if rest != "" {
			pad = strings.Repeat(" ", labelW-utf8.RuneCountInString(label)+2)
		}
		out = append(out, l.paint(mark, markStyle)+" "+l.paint(label, labelStyle)+pad+rest)
	}
	step := func(s liveStep) {
		count := ""
		if s.total > 0 {
			count = fmt.Sprintf("%d/%d", s.done, s.total)
		}
		if !s.over.IsZero() {
			took := s.over.Sub(s.began)
			mark, style := "✓", "32"
			if s.failed {
				mark, style = "✗", "31"
			}
			add(mark, style, s.label, "", l.paint(strings.TrimSpace(count+"  "+formatTook(took, true)), "2"))
			return
		}
		rest := count
		if bar && s.total > 0 {
			full := barCells * min(s.done, s.total) / s.total
			rest = l.paint(strings.Repeat("━", full), "36") + l.paint(strings.Repeat("─", barCells-full), "2") + "  " + count
		}
		if took := l.now().Sub(s.began); took >= time.Second {
			if rest != "" {
				rest += "  "
			}
			rest += l.paint(formatTook(took, false), "2")
		}
		frames := []rune(spinner)
		add(string(frames[l.frame%len(frames)]), "36", s.label, "1", rest)
		if s.hint != "" {
			out = append(out, "  "+l.paint(clip(s.hint, room-2), "2"))
		}
	}
	for i, g := range l.groups {
		if g.name != rootGroup && len(g.steps)+len(ahead[i]) > 0 {
			out = append(out, l.paint(clip(g.name, room), "1"))
		}
		for _, s := range g.steps {
			step(s)
		}
		for _, label := range ahead[i] {
			add("○", "2", label, "2", "")
		}
	}
	return out
}

func (l *liveSteps) paint(s, style string) string {
	if !l.color || s == "" || style == "" {
		return s
	}
	return "\x1b[" + style + "m" + s + "\x1b[0m"
}

// clip cuts s to w columns, ending it in … when it was longer.
func clip(s string, w int) string {
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(r[:max(w-1, 0)]) + "…"
}

// formatTook is "3.2s" or, without tenths, "3s"; "1m 04s" from a minute.
func formatTook(d time.Duration, tenths bool) string {
	if d >= time.Minute {
		s := int(d.Seconds())
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	if tenths {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}
