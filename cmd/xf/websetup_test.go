package main

import (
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
