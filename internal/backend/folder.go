package backend

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ashish10alex/xf/internal/project"
)

// Folder is what xf web calls a plain folder, one that is no tool's project
// and is opened only to edit its files (ADR 0054). It is not one of Names:
// Detect never finds it, and nothing compiles it.
const Folder = "folder"

// DetectOrFolder is Detect for xf web, which opens plain folders too: with
// want Folder, dir is one when CheckFolder lets it be.
func DetectOrFolder(dir, want string) (string, error) {
	if want != Folder {
		return Detect(dir, want)
	}
	if err := CheckFolder(dir); err != nil {
		return "", err
	}
	return Folder, nil
}

// CheckFolder says why dir can't be opened as a plain folder: it is no
// folder, or it is the home folder or a disk's root, whose every file
// would be listed and watched (and on a Mac, asked permission for).
func CheckFolder(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a folder: %s", dir)
	}
	at, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if real := project.RealPath(at); filepath.Dir(real) == real {
		return errors.New("xf doesn't open a whole disk as a folder: open a folder in it")
	}
	// The same folder however it is spelled: a Mac's disk takes any case.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if h, err := os.Stat(home); err == nil && os.SameFile(info, h) {
			return errors.New("xf doesn't open your whole home folder: open a folder in it")
		}
	}
	return nil
}
