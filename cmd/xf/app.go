package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/macapp"
)

// runApp is xf app: xf web in windows of its own on a Mac, with its own
// Dock icon (ADR 0050); xf app install puts xf.app in ~/Applications so
// Spotlight, Launchpad and the Dock start it.
func runApp(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "install":
			return appInstall(args[1:], false)
		case "uninstall":
			return appInstall(args[1:], true)
		case "refresh":
			return appRefresh(args[1:])
		}
	}
	fs := flag.NewFlagSet("xf app", flag.ContinueOnError)
	pf := addProjectFlags(fs)
	sf := addSettingFlags(fs, config.Keys...)
	port := fs.Int("port", 0, "the `port` to listen on, on 127.0.0.1 (default: any free port)")
	commandUsage(fs, "xf app [flags] [folder or file]\n       xf app install [--dir dir]\n       xf app uninstall [--dir dir]",
		"Open xf web in a Mac app of its own: native windows with xf's icon in the Dock\n"+
			"and ⌘Tab, rather than a browser's. It opens the project in the working directory\n"+
			"(or --dir), or outside any project, the projects xf has opened. Like xf web, it\n"+
			"takes a folder or a file to open.\n"+
			"xf app install writes xf.app in ~/Applications (or --dir), which starts it from\n"+
			"Spotlight, Launchpad or the Dock with no terminal; it runs the xf that installed\n"+
			"it, so an upgrade of that xf is the app's too. xf app uninstall removes it.\n"+
			"⌘Q quits, and so does closing every window for 45s (--web-auto-exit-seconds).")
	if help, err := parseArgs(fs, args); help || err != nil {
		return err
	}
	path, err := pathArg(fs, pf, false)
	if err != nil {
		return err
	}
	if v := *sf.values[config.KeyWebAutoExitSeconds]; v != "" {
		if err := config.Check(config.KeyWebAutoExitSeconds, v); err != nil {
			return fmt.Errorf("--%s: %w", config.Flags[config.KeyWebAutoExitSeconds], err)
		}
	}
	if runtime.GOOS != "darwin" {
		return macapp.ErrNotMac
	}
	return startWeb(pf, sf, webStart{cmdName: "xf app", port: *port, native: true, path: path})
}

// parseEnv reads env -0's output after mark, leaving out the variables
// that belong to the shell that printed them.
func parseEnv(out []byte, mark string) (map[string]string, bool) {
	i := bytes.LastIndex(out, []byte(mark))
	if i < 0 {
		return nil, false
	}
	env := map[string]string{}
	for _, kv := range bytes.Split(out[i+len(mark):], []byte{0}) {
		k, v, ok := strings.Cut(string(kv), "=")
		if !ok || k == "" {
			continue
		}
		switch k {
		case "_", "PWD", "OLDPWD", "SHLVL", "PS1", "PS2":
			continue
		}
		env[k] = v
	}
	return env, len(env) > 0
}

// appInstall is xf app install (or with remove, uninstall).
func appInstall(args []string, remove bool) error {
	name := "xf app install"
	if remove {
		name = "xf app uninstall"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	dir := fs.String("dir", "", "the `folder` for xf.app (default: ~/Applications)")
	commandUsage(fs, name+" [--dir dir]", "Write (or remove) xf.app, the Mac app xf app runs.")
	if help, err := parseArgs(fs, args); help || err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v (the folder is --dir; see %s --help)", fs.Args(), name)
	}
	if runtime.GOOS != "darwin" {
		return macapp.ErrNotMac
	}
	d := *dir
	if d == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		d = filepath.Join(home, "Applications")
	}
	if remove {
		app, err := macapp.Uninstall(d)
		if err != nil {
			return err
		}
		fmt.Println("removed", app)
		return nil
	}
	exe, err := installedExe()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	app, err := macapp.Install(d, exe, appVersion())
	if err != nil {
		return err
	}
	if err := macapp.Register(app); err != nil {
		fmt.Fprintln(os.Stderr, "xf app install:", err)
	}
	fmt.Printf("installed %s, which runs %s\n", app, exe)
	fmt.Println("Open it from Spotlight or Launchpad (\"xf\"); while it runs, right-click its Dock icon,")
	fmt.Println("Options, Keep in Dock to start it from there.")
	return nil
}

// appRefresh is xf app refresh: copies an upgraded xf into an already
// installed xf.app ahead of its next launch, so launch doesn't have to
// copy, sign and re-exec it first. A missing xf.app is a no-op.
func appRefresh(args []string) error {
	fs := flag.NewFlagSet("xf app refresh", flag.ContinueOnError)
	dir := fs.String("dir", "", "the `folder` holding xf.app (default: ~/Applications)")
	commandUsage(fs, "xf app refresh [--dir dir]", "Copy an upgraded xf into an installed xf.app ahead of its next launch.")
	if help, err := parseArgs(fs, args); help || err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v (the folder is --dir; see xf app refresh --help)", fs.Args())
	}
	if runtime.GOOS != "darwin" {
		return macapp.ErrNotMac
	}
	d := *dir
	if d == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		d = filepath.Join(home, "Applications")
	}
	app := filepath.Join(d, macapp.BundleName)
	inApp := filepath.Join(app, "Contents", "MacOS", "xf")
	if _, err := os.Stat(inApp); err != nil {
		return nil
	}
	changed, err := macapp.Refresh(inApp)
	if err != nil {
		return err
	}
	newInfo, err := macapp.SyncInfo(inApp, appVersion())
	if err != nil {
		return err
	}
	if newInfo {
		if err := macapp.Register(app); err != nil {
			fmt.Fprintln(os.Stderr, "xf app refresh:", err)
		}
	}
	if changed {
		fmt.Println("refreshed", app)
	}
	return nil
}

// installedExe is the xf the app should be a copy of: this one, by the
// path it was started as, so the app follows a Homebrew link's upgrades.
// Run from a bundle, the xf that bundle came from.
func installedExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if macapp.InBundle(exe) {
		if src := macapp.Source(exe); src != "" {
			exe = src
		}
	}
	if !filepath.IsAbs(exe) {
		return "", fmt.Errorf("xf's path %s isn't absolute", exe)
	}
	return exe, nil
}

// appVersion is the version the bundle says it is: the release's, or 0
// for a build from a commit.
func appVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(bi.Main.Version, "v") && !pseudoVersion.MatchString(bi.Main.Version) {
		return strings.TrimSuffix(bi.Main.Version, "+dirty")
	}
	return "0"
}

// bundled reports whether this xf was started as xf.app.
func bundled() bool { return asApp }

// asApp is whether macOS started this xf as xf.app. Launch Services
// sets __CFBundleIdentifier for an app it opens; the executable's path
// can't tell, as it opens the file the bundle's link points to. It is
// taken out of the environment, so the programs xf starts don't have it:
// an xf typed in the app's terminal tab is a terminal's.
var asApp = func() bool {
	if runtime.GOOS != "darwin" || os.Getenv("__CFBundleIdentifier") != macapp.BundleID {
		return false
	}
	_ = os.Unsetenv("__CFBundleIdentifier")
	return true
}()
