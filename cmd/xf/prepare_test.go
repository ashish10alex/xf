package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/project"
)

func writeProject(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPreparedCompileIsUsedOnlyWhileTheProjectIsUnchanged: a check takes
// the compile started ahead of it, unless a file changed since it started or
// it finished too long ago.
func TestPreparedCompileIsUsedOnlyWhileTheProjectIsUnchanged(t *testing.T) {
	const prod = "--schema-suffix=prod"
	for _, c := range []struct {
		name  string
		after func(t *testing.T, root string, o *optionSources) // once it is prepared
		want  int32
	}{
		{"unchanged", func(*testing.T, string, *optionSources) {}, 1},
		{"file saved", func(t *testing.T, root string, _ *optionSources) {
			writeProject(t, root, "definitions/orders.sqlx", "select 1 as id, 2 as amount")
		}, 2},
		{"file added", func(t *testing.T, root string, _ *optionSources) {
			writeProject(t, root, "definitions/more.sqlx", "select 1")
		}, 2},
		{"finished long ago", func(_ *testing.T, _ string, o *optionSources) {
			o.mu.Lock()
			o.wt[prod].finishedAt = time.Now().Add(-2 * preparedTTL)
			o.mu.Unlock()
		}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			writeProject(t, root, "workflow_settings.yaml", "defaultProject: proj\n")
			writeProject(t, root, "definitions/orders.sqlx", "select 1 as id")
			o := newOptionSources("dataform", root, nil)
			var calls atomic.Int32
			o.compileWT = func(context.Context, []string) (*project.Graph, error) {
				calls.Add(1)
				return project.NewGraph(nil), nil
			}
			o.prepare(prod)
			<-o.wt[prod].done
			c.after(t, root, o)
			if _, err := o.worktree(context.Background(), prod, []string{prod}, "sig"); err != nil {
				t.Fatal(err)
			}
			if got := calls.Load(); got != c.want {
				t.Errorf("compiled %d times, want %d", got, c.want)
			}
		})
	}
}

// TestCheckJoinsAPreparedCompileUnderWay: a check waits for the compile
// started ahead of it, and preparing twice starts one.
func TestCheckJoinsAPreparedCompileUnderWay(t *testing.T) {
	const prod = "--schema-suffix=prod"
	root := t.TempDir()
	writeProject(t, root, "workflow_settings.yaml", "defaultProject: proj\n")
	o := newOptionSources("dataform", root, nil)
	var calls atomic.Int32
	gate := make(chan struct{})
	o.compileWT = func(context.Context, []string) (*project.Graph, error) {
		calls.Add(1)
		<-gate
		return project.NewGraph(nil), nil
	}
	o.prepare(prod)
	o.prepare(prod)
	time.AfterFunc(20*time.Millisecond, func() { close(gate) })
	if g, err := o.worktree(context.Background(), prod, []string{prod}, "sig"); err != nil || g == nil {
		t.Fatal(g, err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("compiled %d times, want 1", got)
	}
}

// TestPrepareCheckStartsWhatTheCheckCompiles: the working tree and commits a
// check will ask for, with the options it will ask with, and no others.
func TestPrepareCheckStartsWhatTheCheckCompiles(t *testing.T) {
	const dev, prod = "--schema-suffix=dev", "--schema-suffix=prod"
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	writeProject(t, root, "workflow_settings.yaml", "defaultProject: proj\n")
	writeProject(t, root, "definitions/orders.sqlx", "base")
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	git("switch", "-q", "-c", "feat")
	writeProject(t, root, "definitions/orders.sqlx", "branch")
	git("commit", "-q", "-am", "branch")

	for _, c := range []struct {
		name string
		req  engine.PrepareRequest
		want []string
	}{
		{"cost", engine.PrepareRequest{Cost: true}, []string{"project base"}},
		{"cost in prod", engine.PrepareRequest{Cost: true, ProdCompilerOptions: prod}, []string{"project base", "worktree " + prod, prod + " base"}},
		{"impact in dev and prod", engine.PrepareRequest{Impact: true, DevCompilerOptions: dev, ProdCompilerOptions: prod}, []string{"project base", "worktree " + dev, "worktree " + prod}},
	} {
		t.Run(c.name, func(t *testing.T) {
			started := make(chan string, 16)
			source := func(name string) *changes.Source {
				return &changes.Source{Root: root, Key: name, Compile: func(_ context.Context, dir string) (*project.Graph, error) {
					sql, err := os.ReadFile(filepath.Join(dir, "definitions", "orders.sqlx"))
					started <- name + " " + string(sql)
					return project.NewGraph(nil), err
				}}
			}
			o := newOptionSources("dataform", root, nil)
			o.byOpts[dev], o.byOpts[prod] = source(dev), source(prod)
			o.compileWT = func(_ context.Context, args []string) (*project.Graph, error) {
				started <- "worktree " + strings.Join(args, " ")
				return project.NewGraph(nil), nil
			}
			c.req.DefaultBranch, c.req.Head = "main", changes.HeadWorktree
			o.prepareCheck(source("project"), c.req)
			got := map[string]int{}
			for range c.want {
				select {
				case s := <-started:
					got[s]++
				case <-time.After(20 * time.Second):
					t.Fatalf("started only %v, want %q", got, c.want)
				}
			}
			for _, w := range c.want {
				if got[w] != 1 {
					t.Errorf("started %v, want %q", got, c.want)
				}
			}
		})
	}
}
