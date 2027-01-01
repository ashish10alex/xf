package macapp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// outside reports whether u leaves xf web, which listens on host: a web
// page or mail link elsewhere, which the system's browser or mail app
// opens instead of the app.
func outside(host, u string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return false
	}
	switch p.Scheme {
	case "http", "https":
		return p.Host != host
	case "mailto":
		return true
	}
	return false
}

// openFilesJS asks a page to show p's files (windows.js), and is true when
// it does: it is on p's project, with nothing over the source pane.
func openFilesJS(p Page) string {
	key, _ := json.Marshal(p.Key)
	files, _ := json.Marshal(append([]string{}, p.Files...))
	return "!!(window.xfOpenFiles && window.xfOpenFiles(" + string(key) + ", " + string(files) + "))"
}

// openProjectJS asks a page to go to p's project (windows.js), and is true
// when it does: it is on the list of projects.
func openProjectJS(p Page) string {
	key, _ := json.Marshal(p.Key)
	return "!!(window.xfOpenProject && window.xfOpenProject(" + string(key) + "))"
}

// downloadPath is where a download named name is saved in dir: under that
// name, numbered when it is taken, as a browser does. It is "" when dir
// can't be read (macOS asks before an app reads Downloads, and the user
// may say no) or every number up to 999 is taken.
func downloadPath(dir, name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
		name = "download"
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	p := filepath.Join(dir, name)
	for i := 1; i < 1000; i++ {
		_, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return p
		}
		if err != nil {
			return ""
		}
		p = filepath.Join(dir, stem+" ("+strconv.Itoa(i)+")"+ext)
	}
	return ""
}
