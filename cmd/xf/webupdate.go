package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/ashish10alex/xf/internal/web"
)

// webUpdater builds the in-app updater for xf app and xf web. restart is
// non-nil when xf owns its windows (xf app) and can relaunch onto the new
// binary after updating.
func webUpdater(restart func()) *web.Updater {
	return &web.Updater{
		Info: func() web.UpdateInfo {
			bi, _ := debug.ReadBuildInfo()
			_, resolved, _, err := resolveUpdateTarget()
			method := installSource
			if err == nil {
				method = detectInstall(resolved, bi)
			}
			return updateInfoFor(bi, method, restart != nil)
		},
		Latest: func(ctx context.Context) (string, error) {
			return latestReleaseContext(ctx, http.DefaultClient)
		},
		Apply: func(ctx context.Context) (web.UpdateResult, error) {
			return applyWebUpdate(ctx)
		},
		Restart: restart,
	}
}

func updateInfoFor(bi *debug.BuildInfo, method installMethod, canRestart bool) web.UpdateInfo {
	current := releaseVersion(bi)
	version := current
	if version == "" {
		version = buildText(func() (*debug.BuildInfo, bool) { return bi, bi != nil }, thisBuild.Time)
	}
	info := web.UpdateInfo{
		Current:      current,
		Version:      version,
		Method:       method.String(),
		CanRestart:   canRestart,
		ReleaseNewer: releaseNewer,
		ReleasesURL:  releasesURL,
	}
	switch method {
	case installRelease:
		info.CanUpdate = true
	case installHomebrew:
		info.CanUpdate = true
		info.Note = "installed with Homebrew"
	case installGo:
		info.CanUpdate = true
		info.Note = "installed with go install"
	case installScoop:
		info.Command = "scoop update xf"
		info.Note = "run xf stop first, then update with Scoop"
	case installWinget:
		info.Command = "winget upgrade --id AshishAlex.xf"
		info.Note = "run xf stop first, then update with winget"
	case installSource:
		info.Note = "built from source — pull the checkout and run just install"
	}
	return info
}

func applyWebUpdate(ctx context.Context) (web.UpdateResult, error) {
	ran, exe, bundleDir, err := resolveUpdateTarget()
	if err != nil {
		return web.UpdateResult{}, err
	}
	bi, _ := debug.ReadBuildInfo()
	method := detectInstall(exe, bi)
	var out bytes.Buffer
	if err := updateContext(ctx, &out, false, exe, bi, method); err != nil {
		if errors.Is(err, errQuiet) {
			return web.UpdateResult{}, errors.New(strings.TrimSpace(out.String()))
		}
		if detail := lastNonEmptyLine(out.String()); detail != "" && !strings.Contains(err.Error(), detail) {
			return web.UpdateResult{}, fmt.Errorf("%w (%s)", err, detail)
		}
		return web.UpdateResult{}, err
	}
	refreshSkills(&out, ran)
	if runtime.GOOS == "darwin" {
		refreshMacApp(&out, &out, ran, bundleDir)
	}
	ver := installedVersion(ctx, ran)
	summary := lastUpdateSummary(out.String(), ver)
	return web.UpdateResult{Version: ver, Summary: summary}, nil
}

// installedVersion reads the version tag from the newly installed binary at
// exe (or xf on PATH if a package manager moved exe).
func installedVersion(ctx context.Context, exe string) string {
	if _, err := os.Stat(exe); err != nil {
		var lerr error
		if exe, lerr = exec.LookPath("xf"); lerr != nil {
			return ""
		}
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vctx, exe, "--version").Output()
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(out))
	if len(fields) >= 2 && fields[0] == "xf" && strings.HasPrefix(fields[1], "v") {
		return fields[1]
	}
	return ""
}

func lastNonEmptyLine(s string) string {
	var last string
	for line := range strings.Lines(s) {
		if t := strings.TrimSpace(line); t != "" {
			last = t
		}
	}
	return last
}

func lastUpdateSummary(output, version string) string {
	for line := range strings.Lines(output) {
		t := strings.TrimSpace(line)
		if strings.Contains(t, "is the latest release") {
			return t
		}
	}
	if version != "" {
		return "updated to " + version
	}
	if last := lastNonEmptyLine(output); last != "" {
		return last
	}
	return "update complete"
}
