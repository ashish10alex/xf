package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ashish10alex/xf/internal/ansi"
	"github.com/ashish10alex/xf/internal/frontend"
)

func testSteps(width int, groups ...stepGroup) (*liveSteps, *bytes.Buffer, *time.Time) {
	if len(groups) == 0 {
		groups = []stepGroup{{words: frontend.ImpactStep, ahead: frontend.ImpactAhead}}
	}
	var buf bytes.Buffer
	now := time.Unix(0, 0)
	return &liveSteps{w: &buf, color: true, now: func() time.Time { return now }, size: func() (int, int) { return width, 24 }, groups: groups}, &buf, &now
}

func stripped(lines []string) []string {
	out := slices.Clone(lines)
	for i := range out {
		out[i] = ansi.Strip(out[i])
	}
	return out
}

func TestLiveStepsShowWhatIsDoneRunningAndToCome(t *testing.T) {
	l, _, now := testSteps(100)
	l.step(rootGroup, frontend.FindingPhase+"develop", 0, 0)
	*now = now.Add(4200 * time.Millisecond)
	l.step(rootGroup, "Dry running", 0, 8)
	l.step(rootGroup, "Dry running", 4, 8)
	l.step(rootGroup, "Dry running", 3, 8) // late: the bar doesn't go back
	*now = now.Add(2 * time.Second)
	want := []string{
		"✓ Find what changed against develop  4.2s",
		"⠋ Compare models with live tables    ━━━━━━━━━━──────────  4/8  2s",
		"  free dry runs: nothing is executed or billed",
		"○ Look up who reads what changed",
	}
	if got := stripped(l.lines()); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLiveStepsNeverWrap(t *testing.T) {
	for _, width := range []int{24, 40, 60, 80} {
		l, _, now := testSteps(width)
		l.step(rootGroup, frontend.FindingPhase+"a-rather-long/branch-name-to-compare-with", 0, 0)
		*now = now.Add(11 * time.Minute)
		l.step(rootGroup, "Dry running", 120, 240)
		*now = now.Add(11 * time.Minute)
		for _, line := range stripped(l.lines()) {
			if n := utf8.RuneCountInString(line); n >= width {
				t.Errorf("width %d: a line of %d: %q", width, n, line)
			}
		}
	}
}

func TestLiveStepsClearWhatTheyDrew(t *testing.T) {
	l, buf, _ := testSteps(100)
	l.step(rootGroup, "Dry running", 1, 2) // three lines: it, its hint, the readers to come
	buf.Reset()
	l.done()
	l.done()
	l.step(rootGroup, "Dry running", 2, 2) // late
	if got := buf.String(); got != "\r\x1b[2A\x1b[J" {
		t.Errorf("done wrote %q", got)
	}
}

// xf check's two checks run side by side, each in a group of its own.
func TestLiveStepsGroupChecksThatRunTogether(t *testing.T) {
	l, _, now := testSteps(100, stepGroup{words: frontend.ImpactStep},
		stepGroup{name: impactGroup, words: frontend.ImpactStep, ahead: frontend.ImpactAhead},
		stepGroup{name: costGroup, words: frontend.CostStep, ahead: frontend.CostAhead})
	l.step(rootGroup, frontend.FindingPhase+"main", 0, 0)
	*now = now.Add(time.Second)
	l.step(impactGroup, "Dry running", 2, 2)
	l.step(costGroup, "Dry running", 1, 2)
	*now = now.Add(500 * time.Millisecond)
	l.finish(impactGroup, false)
	want := []string{
		"✓ Find what changed against main    1.0s",
		"Column impact",
		"✗ Compare models with live tables   2/2  0.5s",
		"Query cost",
		"⠋ Dry run the branch's queries      ━━━━━━━━━━──────────  1/2",
		"  free: nothing is executed or billed",
		"○ Dry run them as they were before",
	}
	if got := stripped(l.lines()); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
