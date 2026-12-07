package frontend

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/gitbranch"
)

func TestMergeBranchesOrder(t *testing.T) {
	all := []gitbranch.Branch{
		{Name: "feat/current", Current: true},
		{Name: "feat/newer"},
		{Name: "master"},
		{Name: "main"},
		{Name: "feat/older"},
		{Name: "develop"},
	}

	// Base is develop: develop comes first, then main and master, then remaining branches.
	got := MergeBranches(all, "develop")
	names := make([]string, len(got))
	for i, b := range got {
		names[i] = b.Name
	}
	want := []string{"develop", "main", "master", "feat/newer", "feat/older"}
	if !slices.Equal(names, want) {
		t.Fatalf("MergeBranches(base=develop) = %v, want %v", names, want)
	}

	// When current branch is develop and base is develop, develop is excluded.
	all[0].Current = false
	all[5].Current = true
	got = MergeBranches(all, "develop")
	names = names[:0]
	for _, b := range got {
		names = append(names, b.Name)
	}
	want = []string{"main", "master", "feat/current", "feat/newer", "feat/older"}
	if !slices.Equal(names, want) {
		t.Fatalf("MergeBranches(current=develop) = %v, want %v", names, want)
	}
}

func TestMergeTags(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	older := now.Add(-3 * time.Hour)
	newer := now.Add(-10 * time.Minute)

	got := MergeTags(gitbranch.Branch{Name: "main", Date: older, OriginDate: newer}, "main", now)
	if !strings.Contains(got, "base") || !strings.Contains(got, "origin newer") || !strings.Contains(got, "10m") {
		t.Errorf("origin newer tag = %q", got)
	}

	got = MergeTags(gitbranch.Branch{Name: "colleague/fix", Remote: true, Date: newer, OriginDate: newer}, "main", now)
	if !strings.Contains(got, "remote") || strings.Contains(got, "local only") {
		t.Errorf("remote tag = %q", got)
	}

	got = MergeTags(gitbranch.Branch{Name: "local-wip", Date: older}, "main", now)
	if !strings.Contains(got, "local only") || !strings.Contains(got, "3h") {
		t.Errorf("local only tag = %q", got)
	}
}
