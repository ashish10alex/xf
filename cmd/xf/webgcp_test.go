package main

import (
	"context"
	"testing"

	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/web"
)

// What compiles a project doesn't hold the repository list up, and a sign-in
// that has expired does.
func TestGCPSetup(t *testing.T) {
	state := map[string]check.StepState{check.StepGit: check.StepDone, gcpauth.StepGcloud: check.StepDone, gcpauth.StepSignIn: check.StepDone,
		check.StepNode: check.StepTodo, check.StepDataform: check.StepWaiting}
	look := gcpSetup(func(context.Context) web.Setup {
		out := web.Setup{Unfinished: true}
		for _, id := range []string{check.StepGit, gcpauth.StepGcloud, gcpauth.StepSignIn, check.StepNode, check.StepDataform} {
			out.Steps = append(out.Steps, check.Step{ID: id, State: state[id]})
		}
		return out
	})
	if s := look(context.Background()); s.Unfinished || len(s.Steps) != 3 {
		t.Errorf("without Node.js: %+v", s)
	}
	for _, id := range []string{check.StepGit, gcpauth.StepSignIn} {
		state[id] = check.StepTodo
		if s := look(context.Background()); !s.Unfinished {
			t.Errorf("without %s: %+v", id, s)
		}
		state[id] = check.StepDone
	}
}
