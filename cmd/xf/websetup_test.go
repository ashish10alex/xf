package main

import (
	"os/exec"
	"testing"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/gcpauth"
)

// Only a Dataform project has the setup list: a dbt one, or a plain folder,
// opens as it did.
func TestSetupListIsDataforms(t *testing.T) {
	for name, want := range map[string]bool{backend.Dataform: true, backend.DBT: false, backend.Folder: false} {
		if got := webSetup(name, config.Loaded{}, false) != nil; got != want {
			t.Errorf("%s has a setup list: %v, want %v", name, got, want)
		}
	}
}

// gcloud found between asking it and looking at the steps, as when two
// projects look at once, is asked again: the banner would say it isn't there.
func TestGcloudCame(t *testing.T) {
	there := func(string) (string, error) { return "gcloud", nil }
	missing := func(string) (string, error) { return "", exec.ErrNotFound }
	gone := gcpauth.CLI{NotFound: true}
	if !gcloudCame(gone, there) || gcloudCame(gone, missing) || gcloudCame(gcpauth.CLI{Error: "no account"}, there) {
		t.Error("want gcloud asked again only once it is found")
	}
}

// The banner's button runs what it shows: the step's command, and gcloud's
// own sign-in as this computer can do it.
func TestSetupAlerts(t *testing.T) {
	got := setupAlerts([]gcpauth.Alert{
		{Step: gcpauth.StepSignIn, Command: gcpauth.LoginCommand},
		{Step: gcpauth.StepCLILogin, Command: gcpauth.CLILoginCommand},
		{Message: "a key file"},
	}, []check.Step{{ID: gcpauth.StepSignIn, Command: "the step's"}}, true)
	if got[0].Command != "the step's" || got[1].Command != gcpauth.CLILoginCommandFor(true) || got[2].Command != "" {
		t.Errorf("alerts = %+v", got)
	}
}
