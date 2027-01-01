package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/dataformapi"
	"github.com/ashish10alex/xf/internal/gcpauth"
)

// repoLookupTimeout is how long looking a project up in the Dataform API
// may take, so being offline doesn't hold xf init or the prod form up.
const repoLookupTimeout = 30 * time.Second

// repoAPI is what a repoLookup asks the Dataform API (dataformapi.Client).
type repoAPI interface {
	FindRepository(ctx context.Context, project, name string) ([]string, error)
	ProdReleases(ctx context.Context, repo dataformapi.Repository) ([]dataformapi.ProdRelease, []string, error)
}

// repoLookup finds a Dataform project's repository in GCP and its release
// configurations, for xf init and the prod form of xf web. It only reads,
// and its errors are one line that says why there is no answer.
type repoLookup struct {
	// project is the GCP project the repository is looked for in.
	project func(ctx context.Context) (string, error)
	connect func(ctx context.Context) (repoAPI, error)
	// api is connect's, once it has been called.
	api repoAPI
}

// newRepoLookup looks in project, or when that is "" in the one the
// project at root names.
func newRepoLookup(root, project string, settings config.Loaded) *repoLookup {
	return &repoLookup{
		project: func(ctx context.Context) (string, error) {
			if project != "" {
				return project, nil
			}
			return gcpProject(ctx, root, settings)
		},
		connect: func(ctx context.Context) (repoAPI, error) { return dataformapi.NewClient(ctx) },
	}
}

// gcpProject is the default project of the project at root: its workflow
// settings', or for one with a dataform.json its compile's.
func gcpProject(ctx context.Context, root string, settings config.Loaded) (string, error) {
	names, err := dataform.ReadWorkflowNames(root)
	if err == nil {
		if names.Project == "" {
			return "", errors.New("no defaultProject in " + dataform.SettingsFile)
		}
		return names.Project, nil
	}
	bin, err := resolveBin(settings)
	if err != nil {
		return "", err
	}
	g, err := dataform.Compile(ctx, bin, root)
	if err != nil {
		return "", err
	}
	if g.DefaultDatabase == "" {
		return "", errors.New("the project names no default GCP project")
	}
	return g.DefaultDatabase, nil
}

// locations are the project looked in and the locations in it that have
// the repository name.
func (l *repoLookup) locations(ctx context.Context, name string) (project string, found []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, repoLookupTimeout)
	defer cancel()
	if project, err = l.open(ctx); err != nil {
		return "", nil, err
	}
	if found, err = l.api.FindRepository(ctx, project, name); err != nil {
		return project, nil, lookupError(err)
	}
	return project, found, nil
}

// releases are the release configurations of the repository name in
// location that aren't disabled, and the names of those that are.
func (l *repoLookup) releases(ctx context.Context, name, location string) ([]dataformapi.ProdRelease, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, repoLookupTimeout)
	defer cancel()
	project, err := l.open(ctx)
	if err != nil {
		return nil, nil, err
	}
	found, disabled, err := l.api.ProdReleases(ctx, dataformapi.Repository{Project: project, Location: location, Name: name})
	if err != nil {
		return nil, nil, lookupError(err)
	}
	return found, disabled, nil
}

func (l *repoLookup) open(ctx context.Context) (project string, err error) {
	if project, err = l.project(ctx); err != nil {
		return "", lookupError(err)
	}
	if l.api == nil {
		if l.api, err = l.connect(ctx); err != nil {
			l.api = nil
			return "", lookupError(err)
		}
	}
	return project, nil
}

// lookupError is err as one line, with how to sign in when that is what
// it lacks.
func lookupError(err error) error {
	if errors.Is(err, dataformapi.ErrAuth) {
		return errors.New("no usable Google sign-in: " + gcpauth.AuthHint())
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("the Dataform API didn't answer in time")
	}
	line, _, _ := strings.Cut(err.Error(), "\n")
	return errors.New(line)
}

// prodSuggester finds the release configurations xf web's prod form
// suggests, for the Dataform project at root with settings. defaultProject
// is its compile's, "" before one.
func prodSuggester(root string, settings config.Loaded) func(ctx context.Context, defaultProject string) ([]dataformapi.ProdRelease, error) {
	return func(ctx context.Context, defaultProject string) ([]dataformapi.ProdRelease, error) {
		return suggestReleases(ctx, newRepoLookup(root, defaultProject, settings), settings,
			func() string { return dataformapi.Origin(ctx, root) })
	}
}

func suggestReleases(ctx context.Context, look *repoLookup, settings config.Loaded, origin func() string) ([]dataformapi.ProdRelease, error) {
	name := settings.DataformRepo
	if name == "" {
		name = dataformapi.RepoNameFromURL(origin())
	}
	if name == "" {
		return nil, errors.New("no origin remote to name the Dataform repository after")
	}
	location := settings.DataformLocation
	if location == "" {
		project, found, err := look.locations(ctx, name)
		if err != nil {
			return nil, err
		}
		if len(found) != 1 {
			return nil, notOnePlace(name, project, found)
		}
		location = found[0]
	}
	releases, _, err := look.releases(ctx, name, location)
	return releases, err
}

// notOnePlace says why found, where the repository name is in project,
// doesn't give its region.
func notOnePlace(name, project string, found []string) error {
	if len(found) == 0 {
		return fmt.Errorf("no Dataform repository %q in %s", name, cmp.Or(project, "the project"))
	}
	return fmt.Errorf("Dataform repository %q is in %s", name, strings.Join(found, " and "))
}
