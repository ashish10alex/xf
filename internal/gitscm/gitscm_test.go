package gitscm

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain gives git a fixed identity and no config of the user's, for the
// tests' commands and Repo's. It is set once for the whole binary: a test
// that sets it with t.Setenv can't be parallel.
func TestMain(m *testing.M) {
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t",
		"GIT_COMMITTER_EMAIL": "t@t", "GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1"} {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

// needGit skips the test where git isn't installed.
func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, file, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixture is a clone of a bare origin, with one commit pushed, and the
// repository opened at its sub folder.
func fixture(t *testing.T) (clone, origin string, r *Repo) {
	t.Helper()
	needGit(t)
	base := t.TempDir()
	origin = filepath.Join(base, "origin.git")
	gitIn(t, base, "init", "-q", "--bare", "-b", "main", origin)
	clone = filepath.Join(base, "clone")
	gitIn(t, base, "clone", "-q", origin, clone)
	gitIn(t, clone, "switch", "-q", "-c", "main")
	write(t, clone, "sub/a.sqlx", "one\ntwo\nthree\n")
	write(t, clone, "top.txt", "top\n")
	gitIn(t, clone, "add", "-A")
	gitIn(t, clone, "commit", "-q", "-m", "first")
	gitIn(t, clone, "push", "-q", "-u", "origin", "main")
	var err error
	if r, err = Open(context.Background(), filepath.Join(clone, "sub")); err != nil {
		t.Fatal(err)
	}
	return clone, origin, r
}

func paths(cs []Change) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Kind+" "+c.Path)
	}
	return out
}

func TestOpenAndStatus(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx := context.Background()
	if r.Prefix != "sub/" {
		t.Errorf("prefix %q", r.Prefix)
	}
	write(t, clone, "sub/a.sqlx", "one\n2\nthree\n")
	write(t, clone, "sub/new file.js", "x\n")
	gitIn(t, clone, "rm", "-q", "top.txt")
	st, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "main" || st.Upstream != "origin/main" || st.Head == "" || st.Op != "" {
		t.Errorf("branch %+v", st)
	}
	if got := paths(st.Staged); !slices.Equal(got, []string{"D top.txt"}) {
		t.Errorf("staged %v", got)
	}
	if got := paths(st.Changes); !slices.Equal(got, []string{"M sub/a.sqlx", "U sub/new file.js"}) {
		t.Errorf("changes %v", got)
	}
	if _, err := Open(ctx, t.TempDir()); !errors.Is(err, ErrNotGit) {
		t.Errorf("outside a repository: %v", err)
	}
}

// CountLines counts each side of a file that is staged and then changed
// again, an untracked file by reading it, and no binary.
func TestCountLines(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx := context.Background()
	write(t, clone, "sub/a.sqlx", "one\n2\nthree\nfour\n")
	gitIn(t, clone, "rm", "-q", "top.txt")
	gitIn(t, clone, "add", "-A")
	write(t, clone, "sub/a.sqlx", "one\n2\nthree\n")
	write(t, clone, "sub/new file.js", "x\ny")
	write(t, clone, "sub/empty.js", "")
	write(t, clone, "sub/bin", "a\x00\n")
	st, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.CountLines(ctx, &st)
	counts := func(cs []Change) map[string][2]int {
		m := map[string][2]int{}
		for _, c := range cs {
			m[c.Path] = [2]int{c.Add, c.Del}
		}
		return m
	}
	if got, want := counts(st.Staged), (map[string][2]int{"sub/a.sqlx": {2, 1}, "top.txt": {0, 1}}); !maps.Equal(got, want) {
		t.Errorf("staged %v, want %v", got, want)
	}
	if got, want := counts(st.Changes), (map[string][2]int{"sub/a.sqlx": {0, 1}, "sub/new file.js": {2, 0}, "sub/empty.js": {}, "sub/bin": {}}); !maps.Equal(got, want) {
		t.Errorf("changes %v, want %v", got, want)
	}
}

// A branch whose upstream was deleted is told from one level with it, and
// one with no upstream can be published where there is an origin.
func TestUpstreamGoneAndOrigin(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx := context.Background()
	if st, _ := r.Status(ctx); st.Gone || st.Ahead != 0 {
		t.Errorf("level with its upstream: %+v", st)
	}
	gitIn(t, clone, "update-ref", "-d", "refs/remotes/origin/main")
	if st, _ := r.Status(ctx); !st.Gone || st.Upstream != "origin/main" {
		t.Errorf("upstream deleted: %+v", st)
	}
	if !r.HasOrigin(ctx) {
		t.Error("no origin in a clone")
	}
	gitIn(t, clone, "remote", "remove", "origin")
	if st, _ := r.Status(ctx); st.Gone || r.HasOrigin(ctx) {
		t.Errorf("origin removed: %+v", st)
	}
}

func TestStageUnstageAndShow(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx := context.Background()
	write(t, clone, "sub/a.sqlx", "one\n2\nthree\n")
	if err := r.Stage(ctx, "sub/a.sqlx"); err != nil {
		t.Fatal(err)
	}
	b, err := r.Show(ctx, "", "sub/a.sqlx", 1<<20)
	if err != nil || b.Text != "one\n2\nthree\n" {
		t.Fatalf("index %+v %v", b, err)
	}
	if b, _ := r.Show(ctx, "HEAD", "sub/a.sqlx", 1<<20); b.Text != "one\ntwo\nthree\n" {
		t.Errorf("HEAD %+v", b)
	}
	if b, _ := r.Show(ctx, "HEAD", "sub/none", 1<<20); b.Exists {
		t.Errorf("a file HEAD hasn't: %+v", b)
	}
	if err := r.Unstage(ctx, "sub/a.sqlx"); err != nil {
		t.Fatal(err)
	}
	st, _ := r.Status(ctx)
	if len(st.Staged) != 0 || len(st.Changes) != 1 {
		t.Errorf("after unstage %+v", st)
	}
	if _, err := r.Show(ctx, "", "../etc/passwd", 10); err == nil {
		t.Error("a path out of the repository was read")
	}
	if err := r.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.Status(ctx); len(st.Staged) != 1 {
		t.Errorf("stage all %+v", st)
	}
	if err := r.UnstageAll(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.Status(ctx); len(st.Staged) != 0 {
		t.Errorf("unstage all %+v", st)
	}
}

func TestSetIndex(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx := context.Background()
	was := "one\ntwo\nthree\n"
	if err := r.SetIndex(ctx, "sub/a.sqlx", "one\nTWO\nthree\n", &was); err != nil {
		t.Fatal(err)
	}
	if b, _ := r.Show(ctx, "", "sub/a.sqlx", 1<<20); b.Text != "one\nTWO\nthree\n" {
		t.Errorf("index %q", b.Text)
	}
	// The page worked from the old index: refused.
	if err := r.SetIndex(ctx, "sub/a.sqlx", "x\n", &was); !errors.Is(err, ErrIndexChanged) {
		t.Errorf("stale: %v", err)
	}
	// A file new to the index.
	write(t, clone, "sub/n.sql", "a\r\nb\r\n")
	if err := r.SetIndex(ctx, "sub/n.sql", "a\n", nil); err != nil {
		t.Fatal(err)
	}
	// The file's CRLF line ends are kept.
	out, _ := exec.Command("git", "-C", clone, "cat-file", "-p", ":sub/n.sql").Output()
	if string(out) != "a\r\n" {
		t.Errorf("crlf: %q", out)
	}
}

func TestCommitAmendAndLog(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx := context.Background()
	if !r.Pushed(ctx) {
		t.Error("the pushed commit isn't pushed")
	}
	write(t, clone, "sub/a.sqlx", "changed\n")
	_ = r.Stage(ctx, "sub/a.sqlx")
	if _, err := r.Commit(ctx, "second\n\nbody", false); err != nil {
		t.Fatal(err)
	}
	if r.Pushed(ctx) {
		t.Error("an unpushed commit is pushed")
	}
	if m, _ := r.HeadMessage(ctx); m != "second\n\nbody" {
		t.Errorf("message %q", m)
	}
	if _, err := r.Commit(ctx, "second, amended", true); err != nil {
		t.Fatal(err)
	}
	log, err := r.Log(ctx, 0, 50)
	if err != nil || len(log) != 2 || log[0].Subject != "second, amended" || !log[0].Unpushed || log[1].Unpushed {
		t.Fatalf("log %+v %v", log, err)
	}
	if !log[0].Head || len(log[0].Parents) != 1 || log[0].Parents[0] != log[1].SHA || len(log[0].Refs) == 0 || log[0].Refs[0].Kind != "head" {
		t.Errorf("head/parents/refs on log[0]: %+v", log[0])
	}
	if log[1].Head || len(log[1].Parents) != 0 {
		t.Errorf("root commit metadata on log[1]: %+v", log[1])
	}
	files, parent, err := r.CommitFiles(ctx, log[0].SHA)
	if err != nil || parent != log[1].SHA || !slices.Equal(paths(files), []string{"M sub/a.sqlx"}) {
		t.Errorf("files %v %q %v", files, parent, err)
	}
	files, parent, _ = r.CommitFiles(ctx, log[1].SHA)
	if parent != "" || len(files) != 2 {
		t.Errorf("first commit's files %v %q", files, parent)
	}
	if more, _ := r.Log(ctx, 1, 50); len(more) != 1 {
		t.Errorf("skip %+v", more)
	}
	if _, err := r.Commit(ctx, "  ", false); err == nil {
		t.Error("an empty message committed")
	}
}

func TestPushPull(t *testing.T) {
	t.Parallel()
	clone, origin, r := fixture(t)
	ctx := context.Background()
	var log []Entry
	r.OnWrite = func(e Entry) { log = append(log, e) }
	write(t, clone, "sub/a.sqlx", "pushed\n")
	_ = r.Stage(ctx, "sub/a.sqlx")
	_, _ = r.Commit(ctx, "to push", false)
	st, _ := r.Status(ctx)
	if st.Ahead != 1 {
		t.Errorf("ahead %d", st.Ahead)
	}
	if _, err := r.Push(ctx, st); err != nil {
		t.Fatal(err)
	}
	// A new branch with no upstream is pushed to origin and tracks it.
	if err := r.NewBranch(ctx, "feature", ""); err != nil {
		t.Fatal(err)
	}
	st, _ = r.Status(ctx)
	if st.Branch != "feature" || st.Upstream != "" {
		t.Fatalf("new branch %+v", st)
	}
	if _, err := r.Push(ctx, st); err != nil {
		t.Fatal(err)
	}
	if st, _ = r.Status(ctx); st.Upstream != "origin/feature" {
		t.Errorf("upstream %q", st.Upstream)
	}
	// Someone else pushes to feature: pull moves forward.
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, filepath.Dir(other), "clone", "-q", "-b", "feature", origin, other)
	write(t, other, "theirs.txt", "x\n")
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "commit", "-q", "-m", "theirs")
	gitIn(t, other, "push", "-q")
	if _, err := r.Pull(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(clone, "theirs.txt")); err != nil {
		t.Error("pull didn't bring their file")
	}
	// Both moved on: refused.
	write(t, other, "theirs.txt", "y\n")
	gitIn(t, other, "commit", "-q", "-am", "theirs 2")
	gitIn(t, other, "push", "-q")
	write(t, clone, "mine.txt", "m\n")
	_ = r.StageAll(ctx)
	_, _ = r.Commit(ctx, "mine", false)
	if _, err := r.Pull(ctx); err == nil {
		t.Error("a pull that can't fast-forward worked")
	}
	if len(log) == 0 || log[len(log)-1].OK || log[len(log)-1].Args[1] != "pull" {
		t.Errorf("log %+v", log[len(log)-1])
	}
	if _, err := r.Push(ctx, Status{}); err == nil {
		t.Error("a detached push worked")
	}
	if err := r.NewBranch(ctx, "bad name", ""); err == nil {
		t.Error("a bad branch name was made")
	}
}

func TestStashes(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx := context.Background()
	write(t, clone, "sub/a.sqlx", "stashed\n")
	write(t, clone, "sub/untracked.sql", "u\n")
	if _, err := r.StashPush(ctx, "wip"); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.Status(ctx); len(st.Changes) != 0 {
		t.Fatalf("after stash %+v", st)
	}
	list, err := r.Stashes(ctx)
	if err != nil || len(list) != 1 || list[0].Index != 0 || !strings.Contains(list[0].Subject, "wip") {
		t.Fatalf("stashes %+v %v", list, err)
	}
	files, err := r.StashFiles(ctx, 0)
	if err != nil || !slices.Equal(paths(files), []string{"M sub/a.sqlx", "U sub/untracked.sql"}) {
		t.Errorf("stash files %v %v", paths(files), err)
	}
	if b, _ := r.Show(ctx, StashRef(0)+"^3", "sub/untracked.sql", 100); b.Text != "u\n" {
		t.Errorf("untracked in the stash %+v", b)
	}
	if _, err := r.StashApply(ctx, 0, false); err != nil {
		t.Fatal(err)
	}
	if list, _ := r.Stashes(ctx); len(list) != 1 {
		t.Error("apply dropped the stash")
	}
	_ = r.Restore(ctx, "sub/a.sqlx")
	_ = os.Remove(filepath.Join(clone, "sub/untracked.sql"))
	if _, err := r.StashApply(ctx, 0, true); err != nil {
		t.Fatal(err)
	}
	if list, _ := r.Stashes(ctx); len(list) != 0 {
		t.Error("pop kept the stash")
	}
	_, _ = r.StashPush(ctx, "")
	if _, err := r.StashDrop(ctx, 0); err != nil {
		t.Fatal(err)
	}
}

func TestMergeInProgress(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx := context.Background()
	gitIn(t, clone, "switch", "-q", "-c", "other")
	write(t, clone, "sub/a.sqlx", "theirs\n")
	gitIn(t, clone, "commit", "-q", "-am", "other")
	gitIn(t, clone, "switch", "-q", "main")
	write(t, clone, "sub/a.sqlx", "ours\n")
	gitIn(t, clone, "commit", "-q", "-am", "ours")
	cmd := exec.Command("git", "merge", "other")
	cmd.Dir = clone
	_ = cmd.Run() // conflicts
	st, _ := r.Status(ctx)
	if st.Op != "merge" || len(st.Conflicts) != 1 || st.Conflicts[0].XY != "UU" {
		t.Fatalf("merge %+v", st)
	}
	if m := r.MergeMessage(ctx); !strings.HasPrefix(m, "Merge branch 'other'") {
		t.Errorf("merge message %q", m)
	}
	if _, err := r.Abort(ctx, "merge"); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.Status(ctx); st.Op != "" {
		t.Errorf("after abort %+v", st)
	}
	cmd = exec.Command("git", "merge", "other")
	cmd.Dir = clone
	_ = cmd.Run()
	write(t, clone, "sub/a.sqlx", "both\n")
	_ = r.Stage(ctx, "sub/a.sqlx")
	if _, err := r.Continue(ctx, "merge", ""); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.Status(ctx); st.Op != "" || len(st.Conflicts) != 0 {
		t.Errorf("after continue %+v", st)
	}
}

func TestWatch(t *testing.T) {
	t.Parallel()
	clone, _, r := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := r.Watch(ctx, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	write(t, clone, "sub/a.sqlx", "watched\n")
	if err := r.Stage(ctx, "sub/a.sqlx"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case <-time.After(2 * time.Second):
		t.Fatal("staging did not wake Watch")
	}
	// Drain any trailing event from the stage operation.
	time.Sleep(100 * time.Millisecond)
	for len(events) > 0 {
		<-events
	}
	// Reading status, log and stashes must not re-trigger Watch (for example via
	// kqueue KQ_NOTE_ATTRIB / fsnotify.Chmod on .git/index on macOS).
	if _, err := r.Status(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Log(ctx, 0, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stashes(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
		t.Fatal("read-only Status/Log/Stashes re-triggered Watch")
	case <-time.After(250 * time.Millisecond):
	}

	// Committing and then pushing in a shell must wake Watch and change Status.Refs,
	// including for nested branches pushed to a newly created refs/remotes subdir.
	drain := func() {
		time.Sleep(100 * time.Millisecond)
		for len(events) > 0 {
			<-events
		}
	}
	if _, err := r.Commit(ctx, "to push", false); err != nil {
		t.Fatal(err)
	}
	drain()
	before, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, clone, "push", "-q")
	select {
	case <-events:
	case <-time.After(2 * time.Second):
		t.Fatal("git push did not wake Watch")
	}
	after, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before.Refs == "" || after.Refs == "" || before.Refs == after.Refs {
		t.Fatalf("Status.Refs did not change on push: before=%q after=%q", before.Refs, after.Refs)
	}

	// Pushing a new nested branch without -u keeps Upstream="" and Ahead=0,
	// yet still wakes Watch and changes Status.Refs (and subsequent pushes on
	// that nested branch also wake Watch).
	gitIn(t, clone, "switch", "-q", "-c", "feat/nested")
	write(t, clone, "sub/a.sqlx", "nested1\n")
	gitIn(t, clone, "commit", "-q", "-am", "nested 1")
	drain()
	beforeNested, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, clone, "push", "-q", "origin", "feat/nested")
	select {
	case <-events:
	case <-time.After(2 * time.Second):
		t.Fatal("first push of nested branch did not wake Watch")
	}
	afterNested, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if beforeNested.Upstream != "" || afterNested.Upstream != "" || beforeNested.Ahead != 0 || afterNested.Ahead != 0 {
		t.Fatalf("unexpected upstream/ahead for push without -u: before=%+v after=%+v", beforeNested, afterNested)
	}
	if beforeNested.Refs == afterNested.Refs {
		t.Fatalf("Status.Refs did not change on push without -u: %q", afterNested.Refs)
	}

	write(t, clone, "sub/a.sqlx", "nested2\n")
	gitIn(t, clone, "commit", "-q", "-am", "nested 2")
	drain()
	gitIn(t, clone, "push", "-q", "origin", "feat/nested")
	select {
	case <-events:
	case <-time.After(2 * time.Second):
		t.Fatal("second push of nested branch did not wake Watch")
	}
}

func TestMergePreviewAndMerge(t *testing.T) {
	t.Parallel()
	clone, origin, r := fixture(t)
	ctx := context.Background()

	// Create a feature branch from main.
	gitIn(t, clone, "switch", "-q", "-c", "feat/orders")

	// Up-to-date preview against main.
	p, err := r.MergePreview(ctx, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != "up-to-date" || p.Ref != "main" || p.AltRef != "" || p.Behind != 0 {
		t.Fatalf("up-to-date preview: %+v", p)
	}

	// Advance origin/main via a second clone so origin/main is ahead of local main.
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, filepath.Dir(other), "clone", "-q", origin, other)
	write(t, other, "sub/from-origin.sqlx", "SELECT 1\n")
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "commit", "-q", "-m", "origin main change")
	gitIn(t, other, "push", "-q", "origin", "main")
	if _, err := r.Fetch(ctx); err != nil {
		t.Fatal(err)
	}

	// Previewing "main" should smartly default to "origin/main" with altRef "main",
	// and see a fast-forward since feat/orders has no extra commits yet.
	p, err = r.MergePreview(ctx, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Ref != "origin/main" || p.AltRef != "main" || p.Status != "fast-forward" || p.Behind != 1 || p.Ahead != 0 {
		t.Fatalf("origin-ahead ff preview: %+v", p)
	}
	if len(p.Commits) != 1 || p.Commits[0].Subject != "origin main change" {
		t.Fatalf("incoming commits: %+v", p.Commits)
	}
	if !strings.Contains(p.RefHint, "ahead of local main") {
		t.Errorf("refHint = %q", p.RefHint)
	}

	// Explicit override to local "main" sees up-to-date and altRef "origin/main".
	pLocal, err := r.MergePreview(ctx, "main", "main")
	if err != nil {
		t.Fatal(err)
	}
	if pLocal.Ref != "main" || pLocal.AltRef != "origin/main" || pLocal.Status != "up-to-date" {
		t.Fatalf("explicit local preview: %+v", pLocal)
	}

	// Add a non-conflicting commit on feat/orders -> clean 3-way merge with origin/main.
	write(t, clone, "sub/feat.sqlx", "SELECT 2\n")
	gitIn(t, clone, "add", "-A")
	gitIn(t, clone, "commit", "-q", "-m", "feat commit")
	p, err = r.MergePreview(ctx, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != "merge" || p.Ahead != 1 || p.Behind != 1 {
		t.Fatalf("clean 3-way preview: %+v", p)
	}
	if p.ConflictChecked && len(p.Conflicts) != 0 {
		t.Fatalf("expected no conflicts, got %v", p.Conflicts)
	}

	// Perform the clean merge.
	if _, err := r.Merge(ctx, p.Ref); err != nil {
		t.Fatalf("clean merge failed: %v", err)
	}
	st, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Op != "" || len(st.Conflicts) != 0 {
		t.Fatalf("status after clean merge: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(clone, "sub/from-origin.sqlx")); err != nil {
		t.Fatalf("expected merged file on disk: %v", err)
	}

	// Create a conflicting change on both feat/orders and a new branch "develop".
	gitIn(t, clone, "branch", "develop")
	write(t, clone, "sub/a.sqlx", "feat version\n")
	gitIn(t, clone, "commit", "-q", "-am", "feat edits a")
	gitIn(t, clone, "switch", "-q", "develop")
	write(t, clone, "sub/a.sqlx", "develop version\n")
	gitIn(t, clone, "commit", "-q", "-am", "develop edits a")
	gitIn(t, clone, "switch", "-q", "feat/orders")

	// Preview predicts the conflict in sub/a.sqlx.
	p, err = r.MergePreview(ctx, "develop", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != "merge" {
		t.Fatalf("conflict preview status: %+v", p)
	}
	if p.ConflictChecked && !slices.Equal(p.Conflicts, []string{"sub/a.sqlx"}) {
		t.Fatalf("expected conflict on sub/a.sqlx, got %v", p.Conflicts)
	}

	// Merging develop stops with conflict and leaves op == "merge".
	if _, err := r.Merge(ctx, "develop"); err == nil {
		t.Fatal("expected merge conflict error")
	}
	st, err = r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Op != "merge" || len(st.Conflicts) != 1 || st.Conflicts[0].Path != "sub/a.sqlx" {
		t.Fatalf("conflict status: %+v", st)
	}
	if _, err := r.Abort(ctx, st.Op); err != nil {
		t.Fatal(err)
	}

	// Invalid/flag refs are rejected.
	if _, err := r.Merge(ctx, "--abort"); err == nil {
		t.Fatal("flag ref should be rejected")
	}
	if _, err := r.Merge(ctx, "nonexistent"); err == nil {
		t.Fatal("nonexistent ref should be rejected")
	}
}
