// Package macapp is xf as a Mac app: xf web's page in native windows of
// its own (WebKit, as Safari has), with its own Dock icon, ⌘Tab entry and
// menu bar, rather than an app window of Chrome, which macOS counts as
// Chrome (ADR 0050). Install writes the xf.app bundle that starts it from
// Spotlight, Launchpad or the Dock.
package macapp

import (
	_ "embed"
	"errors"
	"runtime"
)

// Icon is xf's icon on the macOS grid: the rounded square inset in a
// transparent 1024px canvas, as the Dock expects, so it sits the size of
// the apps beside it.
//
//go:embed icon-1024.png
var Icon []byte

// Options are what Run needs of xf web.
type Options struct {
	// URL is the page the first window opens, and File > New Window.
	URL string
	// Host is xf web's host:port. A page elsewhere opens in the system's
	// browser.
	Host string
	// Icon is the PNG the Dock shows when xf runs outside its bundle.
	Icon []byte
	// Activate brings the app to the front once its window is open, as
	// a start from a terminal needs, and a start from the Dock that a
	// privacy prompt interrupted.
	Activate bool
	// Open opens the files and folders macOS hands the app (Finder's Open
	// With, a drop on the Dock icon, File > Open…) and is the pages that show them. Its
	// error says which it couldn't open; the pages of the rest still show.
	// It is called off the main thread.
	Open func(paths []string) ([]Page, error)
	// Recent is what File > Open Recent lists, asked each time it shows, on
	// the main thread.
	Recent func() []Recent
	// Quit stops xf web, as ctrl+c in its terminal does.
	Quit func()
	// Stopped is closed once xf web has stopped, however it was stopped:
	// Quit, its auto-exit, or the page's own quit.
	Stopped <-chan struct{}
	// Log says what went wrong that no page can show.
	Log func(line string)
}

// Page is an open project's page and the files in it to show.
type Page struct {
	// Key is the project's, which a page on it knows itself by.
	Key string
	// URL opens the project on the last of Files.
	URL string
	// Files are paths in the project, with / between their folders; none
	// for a folder opened itself.
	Files []string
}

// Recent is a project File > Open Recent lists.
type Recent struct {
	Title string
	// Open opens it and is its page. It is called off the main thread.
	Open func() (Page, error)
}

// ErrNotMac is Run off a Mac.
var ErrNotMac = errors.New("xf app runs on macOS only: use xf web --app for an app window of Chrome or Edge")

// Run shows xf web's page in a window of its own until xf web stops or
// the app is quit. It must be called on the main thread: on a Mac, xf
// locks its main goroutine to it before main runs.
func Run(o Options) error {
	if runtime.GOOS != "darwin" {
		return ErrNotMac
	}
	return run(o)
}
