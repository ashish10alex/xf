package main

import (
	"cmp"
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/dataformapi"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/remote"
	"github.com/ashish10alex/xf/internal/runhistory"
	"github.com/ashish10alex/xf/internal/runjobs"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// keptRuns is a project's kept runs, as xf web's history has them.
type keptRuns struct {
	store *runhistory.Store
	root  string

	mu sync.Mutex
	wh warehouse.Warehouse
}

func (k *keptRuns) List() ([]runhistory.Entry, error) { return k.store.Load(k.root) }

func (k *keptRuns) Refresh(ctx context.Context, e runhistory.Entry) (runhistory.Entry, error) {
	var jobs runjobs.JobReader
	if c, ok := k.client().(warehouse.JobLister); ok {
		jobs = c
	}
	return k.store.PutRefreshed(k.root, e, runhistory.Refresh(ctx, jobs, e))
}

func (k *keptRuns) Clear() error { return k.store.Clear(k.root, time.Now()) }

// client is a warehouse client, nil while there are no credentials for
// one: a client is tried for again the next time.
func (k *keptRuns) client() warehouse.Warehouse {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.wh == nil {
		// Not a run's context: the client outlives the run it is made for.
		if c, err := newWarehouse(context.Background()); err == nil {
			k.wh = c
		}
	}
	return k.wh
}

// addRunJobs has xf web follow the BigQuery jobs of the runs of a Dataform
// project, and keep its runs: a CLI run gets a report of its jobs, as an
// API run has, and both are put in the project's history. The channel it
// returns is closed once the CLI has said whether it can prefix the IDs of
// a run's jobs: a run started before that goes without a prefix.
func addRunJobs(deps *frontend.Deps, root string, b dataform.Backend, client *remote.Client) <-chan struct{} {
	k := &keptRuns{root: root}
	if dir := sessionDir(); dir != "" {
		k.store = &runhistory.Store{Dir: filepath.Join(filepath.Dir(dir), "runs")}
		deps.Runs = k
	}
	record := func(e runhistory.Entry, run *project.Run) *project.Run {
		if k.store == nil {
			return run
		}
		return k.store.Record(root, e, run)
	}

	// The CLI is asked once, in xf web while the user finds something to
	// run, whether it can prefix the IDs of a run's jobs.
	var prefixes atomic.Bool
	asked := make(chan struct{})
	go func() {
		defer close(asked)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		prefixes.Store(b.PrefixesJobs(ctx))
	}()
	// next is the ID of the next CLI run, so that the command shown before
	// a run is the one that runs.
	var mu sync.Mutex
	next := runhistory.NewID()
	prefixed := func(o project.RunOptions, id string) project.RunOptions {
		// xf run's own --job-prefix stands: its jobs are then followed by
		// the targets they write alone.
		if prefixes.Load() && !cmdrun.GivesFlag(o.Args, "--job-prefix") {
			o.JobPrefix = "xf-" + id
		}
		return o
	}

	if start := deps.StartRun; start != nil {
		deps.RunCommand = func(o project.RunOptions) string {
			mu.Lock()
			defer mu.Unlock()
			return b.RunCommand(root, prefixed(o, next))
		}
		deps.StartRun = func(ctx context.Context, o project.RunOptions) (*project.Run, error) {
			mu.Lock()
			id := next
			next = runhistory.NewID()
			mu.Unlock()
			o = prefixed(o, id)
			run, err := start(ctx, o)
			if err != nil {
				return nil, err
			}
			// The CLI runs its jobs in the project of its credentials file,
			// else in the Application Default Credentials' own.
			opts := runjobs.Options{}
			opts.Project, opts.Location = dataform.JobTarget(root)
			if wh := k.client(); wh != nil {
				if jobs, ok := wh.(warehouse.JobLister); ok {
					opts.Jobs, opts.Active = jobs, jobs
				}
				opts.Project = cmp.Or(opts.Project, billingProject(ctx, func(context.Context) (warehouse.Warehouse, error) { return wh, nil }, ""))
			}
			if g := client.State().Graph; g != nil {
				opts.Project, opts.Location = cmp.Or(opts.Project, g.DefaultDatabase), cmp.Or(opts.Location, g.DefaultLocation)
				targets := make([]project.Target, 0, len(g.Actions))
				for _, a := range g.Actions {
					targets = append(targets, a.Target)
				}
				opts.Match = runjobs.Matcher(targets)
			}
			if o.JobPrefix != "" {
				opts.Prefix = runjobs.Prefix(o.JobPrefix)
			}
			e := runhistory.Entry{ID: id, Via: runhistory.ViaCLI, Project: opts.Project, Location: opts.Location, Deferred: o.Deferred}
			return record(e, runjobs.Track(run, opts)), nil
		}
	}
	if start := deps.StartAPIRun; start != nil {
		deps.StartAPIRun = func(ctx context.Context, opts dataformapi.Options) (*project.Run, error) {
			run, err := start(ctx, opts)
			if err != nil {
				return nil, err
			}
			return record(runhistory.Entry{ID: runhistory.NewID(), Via: runhistory.ViaAPI, Deferred: opts.Deferred}, run), nil
		}
	}
	if watch := deps.WatchWorkflow; watch != nil {
		deps.WatchWorkflow = keepWatched(watch, record)
	}
	return asked
}

// keepWatched has watch keep each workflow it follows with record, as
// external.
func keepWatched(watch watchFunc, record func(runhistory.Entry, *project.Run) *project.Run) watchFunc {
	return func(ctx context.Context, ref dataformapi.InvocationRef, base dataformapi.Repository) (*project.Run, *dataformapi.Invocation, error) {
		run, inv, err := watch(ctx, ref, base)
		if err != nil {
			return nil, nil, err
		}
		// Watching it again keeps it once: the invocation's ID is the
		// run's, and it started when the invocation did.
		e := runhistory.Entry{ID: ref.ID, Via: runhistory.ViaExternal, Started: inv.Started()}
		return record(e, run), inv, nil
	}
}
