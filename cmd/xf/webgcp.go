package main

import (
	"context"
	"slices"
	"sync"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/dataformapi"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/web"
)

// webGCP is what xf web opens a Dataform repository from Google Cloud with
// (ADR 0058).
func webGCP() *web.GCP {
	return &web.GCP{
		Setup:    gcpSetup(webSetup(backend.Dataform, config.Loaded{}, false)),
		Projects: gcpProjects,
		QuotaProject: func() string {
			return gcpauth.Lookup{Offline: true}.ADC(context.Background()).QuotaProject
		},
		Repositories: func(ctx context.Context, project string) ([]dataformapi.RepositoryGit, []string, error) {
			c, err := dataformapi.NewClient(ctx)
			if err != nil {
				return nil, nil, err
			}
			return c.Repositories(ctx, project)
		},
		Releases: func(ctx context.Context, repo dataformapi.Repository) ([]dataformapi.ProdRelease, error) {
			ctx, cancel := context.WithTimeout(ctx, repoLookupTimeout)
			defer cancel()
			c, err := dataformapi.NewClient(ctx)
			if err != nil {
				return nil, lookupError(err)
			}
			found, _, err := c.ProdReleases(ctx, repo)
			if err != nil {
				return nil, lookupError(err)
			}
			return found, nil
		},
	}
}

// gcpSetup is all, a project's setup list, with only the steps that listing
// and downloading a repository need: Git and a Google sign-in. What compiles
// a project waits until one is open, whose page has the whole list.
func gcpSetup(all func(ctx context.Context) web.Setup) func(ctx context.Context) web.Setup {
	return func(ctx context.Context) web.Setup {
		s := all(ctx)
		out := web.Setup{Alerts: s.Alerts}
		for _, step := range s.Steps {
			switch step.ID {
			case check.StepGit:
				step.For = "Downloads the repository, and commits your changes."
			case gcpauth.StepGcloud:
			case gcpauth.StepSignIn:
				step.For = "Lets xf list your Dataform repositories, and dry run your queries, as you."
			default:
				continue
			}
			out.Steps = append(out.Steps, step)
		}
		// One that has expired counts here: without it nothing can be listed.
		out.Unfinished = slices.ContainsFunc(out.Steps, func(s check.Step) bool { return s.State != check.StepDone })
		return out
	}
}

// gcpProjects are the Google Cloud projects to suggest: gcloud's current one,
// and the one the sign-in's calls count against. Both are read from this
// computer.
func gcpProjects(ctx context.Context) []web.GCPProject {
	var cli gcpauth.CLI
	var adc gcpauth.ADC
	var wg sync.WaitGroup
	wg.Go(func() { cli = gcpauth.Lookup{Offline: true}.Gcloud(ctx) })
	wg.Go(func() { adc = gcpauth.Lookup{Offline: true}.ADC(ctx) })
	wg.Wait()
	return []web.GCPProject{
		{ID: cli.Project, From: "gcloud's current project"},
		{ID: adc.QuotaProject, From: "the project your Google sign-in uses"},
	}
}
