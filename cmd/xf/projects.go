package main

import (
	"os"

	"github.com/charmbracelet/x/term"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/commanduse"
	"github.com/ashish10alex/xf/internal/session"
)

// sessionDir is where sessions are kept, or "" when the user has no home
// directory to keep them in.
func sessionDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return session.Dir(os.Getenv, home)
}

// commandUses keeps how often the palette's commands are done, beside the
// sessions; nil, keeping nothing, when the user has no home directory.
func commandUses() *commanduse.Store {
	dir := sessionDir()
	if dir == "" {
		return nil
	}
	return commanduse.Open(commanduse.Path(dir))
}

// rememberedProjects are the projects xf has opened before that are still
// projects, and the plain folders, most recent first.
func rememberedProjects() []session.Project {
	dir := sessionDir()
	if dir == "" {
		return nil
	}
	return session.Projects(dir, backend.DetectOrFolder)
}

// interactive says someone is at a terminal to answer prompts.
func interactive() bool {
	return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
}
