package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/dataformapi"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gitbranch"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/web"
	"github.com/atotto/clipboard"
)

// pathArg is the folder or file xf web and xf app are given to open, ""
// for none. xf scratch takes none.
func pathArg(fs *flag.FlagSet, pf projectFlags, scratch bool) (string, error) {
	switch {
	case fs.NArg() == 0:
		return "", nil
	case scratch:
		return "", fmt.Errorf("unexpected arguments: %v (see %s --help)", fs.Args(), fs.Name())
	case fs.NArg() > 1:
		return "", fmt.Errorf("%s opens one folder or file, after its flags: %v (see %s --help)", fs.Name(), fs.Args(), fs.Name())
	case *pf.dir != "":
		return "", errors.New("give a folder or --dir, not both")
	}
	return fs.Arg(0), nil
}

// find is the project to start in, and the file in it to show, "" for the
// one shown last.
func (o webStart) find(pf projectFlags) (root, name, file string, err error) {
	if o.path == "" {
		root, name, err = pf.find()
		return root, name, "", err
	}
	return findPath(o.path, *pf.backend)
}

// findPath says what opening path opens: a folder as the project it is the
// root of, or a plain folder (ADR 0054); a file in the project it is in,
// however far up, or the folder it is in. tool, when not "", is the
// --backend of a folder that is the root of two. file is path's in root,
// with / between its folders.
func findPath(path, tool string) (root, name, file string, err error) {
	at, err := filepath.Abs(path)
	if err != nil {
		return "", "", "", err
	}
	info, err := os.Stat(at)
	if err != nil {
		return "", "", "", err
	}
	if info.IsDir() {
		name, err = backend.Detect(at, tool)
		if errors.Is(err, backend.ErrNoProject) && tool == "" {
			name, err = backend.DetectOrFolder(at, backend.Folder)
		}
		return at, name, "", err
	}
	// A link to a file elsewhere (a dotfile kept in a repository) opens
	// where the file is: the page reads no file outside its folder.
	if real := project.RealPath(at); filepath.Dir(real) != project.RealPath(filepath.Dir(at)) {
		at = real
	}
	dir := filepath.Dir(at)
	for d := dir; ; d = filepath.Dir(d) {
		name, err = backend.Detect(d, tool)
		if err == nil {
			rel, err := filepath.Rel(d, at)
			return d, name, filepath.ToSlash(rel), err
		}
		if !errors.Is(err, backend.ErrNoProject) {
			return "", "", "", err
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if tool != "" {
		return "", "", "", fmt.Errorf("%s is in no %s project", at, tool)
	}
	name, err = backend.DetectOrFolder(dir, backend.Folder)
	return dir, name, filepath.Base(at), err
}

// openWebFolder makes what xf web needs of a plain folder: files, git and
// a terminal, with no tool to compile or run anything. o, which opens an
// action's file in another editor, has none to open.
func openWebFolder(root string, settings config.Loaded) (*web.Project, error) {
	if err := backend.CheckFolder(root); err != nil {
		return nil, err
	}
	p := &web.Project{
		Deps: frontend.Deps{
			Backend:       backend.Folder,
			Root:          root,
			Engine:        noEngine{},
			Copy:          clipboard.WriteAll,
			OpenURL:       browserOpener(),
			Notice:        strings.Join(settings.Warnings, "; "),
			CommandUses:   commandUses(),
			Git:           func(ctx context.Context) (dataformapi.GitState, error) { return dataformapi.ReadGit(ctx, root) },
			Branches:      gitbranch.Repo{Dir: root},
			DefaultBranch: cmp.Or(settings.DefaultBranch, config.DefaultBranch),
		},
	}
	applyPageSettings(p, settings)
	keepSession(p, root, backend.Folder)
	return p, nil
}
