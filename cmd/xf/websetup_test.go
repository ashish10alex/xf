package main

import (
	"testing"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/config"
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
