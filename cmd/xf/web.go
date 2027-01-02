package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/backend/dbt"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/gitbranch"
	"github.com/ashish10alex/xf/internal/macapp"
	"github.com/ashish10alex/xf/internal/session"
	"github.com/ashish10alex/xf/internal/web"
	"github.com/ashish10alex/xf/nvim"
	"github.com/atotto/clipboard"
)

// runWeb is xf web: the browser UI (see package web), for the
// project in the working directory or, outside any, the projects xf has
// opened before. It runs until ctrl+c, ctrl+c in the projects page, or
// every page has been closed for webAutoExitSeconds.
func runWeb(args []string) error { return serveWeb(false, args) }

// runScratch is xf scratch: xf web opened on a new empty scratch query, in
// the project in the working directory or, outside any, on its own.
func runScratch(args []string) error { return serveWeb(true, args) }

// serveWeb is xf web, or with scratch set xf scratch.
func serveWeb(scratch bool, args []string) error {
	cmdName := "xf web"
	if scratch {
		cmdName = "xf scratch"
	}
	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	pf := addProjectFlags(fs)
	sf := addSettingFlags(fs, config.Keys...)
	port := fs.Int("port", 0, "the `port` to listen on, on 127.0.0.1 (default: any free port)")
	noOpen := fs.Bool("no-open", false, "print the URL without opening a browser")
	app := fs.Bool("app", false, "open the page in an app window of Chrome, Edge or Chromium, where ctrl+n moves in lists instead of opening a browser window: --web-browser app for this run")
	allowHost := fs.String("allow-host", "", "also answer requests to these comma-separated `names`, such as a tailscale serve's; every request then needs the token the printed URL carries")
	var projectFlag, locationFlag, warehouseFlag *string
	if scratch {
		warehouseFlag = fs.String("warehouse", "", "the `warehouse` a standalone scratch runs against: bigquery, databricks or snowflake (default: the project's warehouse, or ask in the browser outside a project)")
		projectFlag = fs.String("project", "", "the BigQuery `project` a new scratch is billed to (default: the project's default, else your credentials' quota project)")
		locationFlag = fs.String("location", "", "the `location` a new scratch runs in (default: the project's default, else BigQuery picks it from the tables)")
		commandUsage(fs, "xf scratch [flags]",
			"Open xf in a browser on a new empty scratch query: a SQL editor that runs in\n"+
				"BigQuery, Databricks or Snowflake, with completion and documentation for tables\n"+
				"and columns. In a Dataform or dbt project (or --dir) it keeps the scratch in\n"+
				".xf/tmp and knows the project's models; pass --warehouse to open a standalone\n"+
				"scratch instead. Outside any project, --warehouse chooses BigQuery, Databricks\n"+
				"or Snowflake (or omit it to pick in the browser), keeping scratches in xf's\n"+
				"user config folder, in tmp.\n"+
				"It listens on 127.0.0.1 only and answers only its own page (with --allow-host,\n"+
				"the URL it prints carries a token every request needs). ctrl+c here quits, and so\n"+
				"does closing every browser window for 45s (--web-auto-exit-seconds; 0 is off, as\n"+
				"it is by default with --allow-host). A run going holds that off until it ends.")
	} else {
		commandUsage(fs, "xf web [flags] [folder or file]",
			"Open xf in a browser: each action's compiled SQL, columns, lineage, dry-run\n"+
				"cost, source editor and Checks page, for the project in the working directory\n"+
				"(or --dir), or outside any project, the projects xf has opened or xf search\n"+
				"found.\n"+
				"A folder that is no project opens to edit its files: the file tree, editor,\n"+
				"search, source control and terminal. A file opens in the project it is in, or\n"+
				"its folder.\n"+
				"It listens on 127.0.0.1 only and answers only its own page (with --allow-host,\n"+
				"the URL it prints carries a token every request needs). Runs belong to xf web,\n"+
				"not to a tab. q in a project goes back to the projects, where typing a path\n"+
				"(~/… or /…) opens a project xf has not opened yet.\n"+
				"ctrl+c here, or in the projects page, quits, and so does closing every browser\n"+
				"window for 45s (--web-auto-exit-seconds; 0 is off, as it is by default with\n"+
				"--allow-host). A run going holds that off until it ends.")
	}
	if help, err := parseArgs(fs, args); help || err != nil {
		return err
	}
	path, err := pathArg(fs, pf, scratch)
	if err != nil {
		return err
	}
	if v := *sf.values[config.KeyWebAutoExitSeconds]; v != "" {
		if err := config.Check(config.KeyWebAutoExitSeconds, v); err != nil {
			return fmt.Errorf("--%s: %w", config.Flags[config.KeyWebAutoExitSeconds], err)
		}
	}
	o := webStart{cmdName: cmdName, port: *port, noOpen: *noOpen, app: *app, scratch: scratch, path: path}
	if scratch {
		wh, err := normalizeScratchWarehouse(*warehouseFlag)
		if err != nil {
			return err
		}
		if wh != "" && *pf.dir != "" {
			return errors.New("--warehouse opens a standalone scratch and cannot be combined with --dir")
		}
		o.warehouse, o.project, o.location = wh, *projectFlag, *locationFlag
	}
	for _, h := range strings.Split(*allowHost, ",") {
		if h = strings.TrimSpace(h); h != "" {
			o.hosts = append(o.hosts, h)
		}
	}
	return startWeb(pf, sf, o)
}

// webStart is how xf web starts: as xf web, xf scratch or xf impact --web.
type webStart struct {
	cmdName     string
	port        int
	noOpen, app bool
	hosts       []string
	// scratch opens a new empty scratch query, in project and location, or
	// standalone against warehouse ("bigquery" or "databricks").
	scratch                      bool
	warehouse, project, location string
	// check opens the Checks page on that tab ("impact" or "cost").
	check string
	// path is the folder or file to open, "" for the working directory's
	// project (folder.go).
	path string
	// native shows the page in the Mac app's own windows (xf app), not a
	// browser.
	native bool
}

// startWeb serves xf web for the project pf finds, or outside any, the
// projects xf has opened, until ctrl+c.
func startWeb(pf projectFlags, sf *settingFlags, o webStart) error {
	cmdName := o.cmdName
	// q in a project goes back to the projects xf has opened, so they are
	// listed even when xf web starts in one. Outside any project, the
	// picker opens one by its path when none is remembered yet.
	cfg := web.Config{
		TermEnv:     nvimTermEnv,
		Projects:    rememberedProjects,
		Open:        func(p session.Project) (*web.Project, error) { return openWebProject(sf, p.Root, p.Backend) },
		OpenScratch: func(wh string) (*web.Project, error) { return standaloneScratch(sf, wh, o.project, o.location, false) },
		Add: func(root, tool string) (bool, error) {
			dir := sessionDir()
			if dir == "" {
				return false, errors.New("no home folder to keep the projects in")
			}
			return session.Add(dir, root, tool)
		},
		Branch: func(ctx context.Context, root string) (string, error) {
			return gitbranch.Repo{Dir: root}.Current(ctx)
		},
		Landing: func(ctx context.Context, emit func([]frontend.InfoRow)) {
			frontend.LandingInfoStream(ctx, landingInfo(), emit)
		},
		Auth:        webAuthAlerts,
		Credentials: gcpauth.Generation,
		GCP:         webGCP(),
	}
	cfg.Theme, cfg.SetTheme = webTheme(sf)
	cfg.Settings = webSettings(sf)
	cfg.Hosts = o.hosts
	sf.remote = len(cfg.Hosts) > 0
	cfg.AutoExit = webAutoExit(sf)
	cfg.Log = func(line string) { fmt.Fprintln(os.Stderr, cmdName+":", line) }
	cfg.Forge = webForge(sf)
	var open, link func(string) error
	var note string
	if o.native {
		// The app's windows send a link elsewhere to the system's browser.
		link = browserOpener()
	} else {
		browser, profile := webBrowser(sf, o.app)
		open, link, note = pageOpener(browser, profile)
	}
	cfg.OpenURL = link
	cfg.ClipboardRead = clipboard.ReadAll
	cfg.ClipboardWrite = clipboard.WriteAll
	if dir := sessionDir(); dir != "" {
		// Beside the sessions: ~/.local/state/xf/web-page.log.
		cfg.PageLog = filepath.Join(filepath.Dir(dir), "web-page.log")
		cfg.Instances = filepath.Join(filepath.Dir(dir), "web")
	}
	if o.scratch && o.warehouse != "" {
		p, err := standaloneScratch(sf, o.warehouse, o.project, o.location, true)
		if err != nil {
			return err
		}
		cfg.Project = p
	} else {
		root, name, file, err := o.find(pf)
		switch {
		case errors.Is(err, backend.ErrNoProject) && *pf.dir == "" && *pf.backend == "" && o.path == "" && o.check == "":
			if o.scratch {
				if wh := inferScratchWarehouse(sf, o.project, o.location); wh != "" {
					p, err := standaloneScratch(sf, wh, o.project, o.location, true)
					if err != nil {
						return err
					}
					cfg.Project = p
				} else {
					cfg.StartScratchPicker = true
				}
			}
		case err != nil:
			return err
		default:
			p, err := openWebProject(sf, root, name)
			if err != nil {
				return err
			}
			if o.scratch {
				p.StartScratch = true
				p.ScratchProject, p.ScratchLocation = o.project, o.location
			}
			p.StartCheck = o.check
			if file != "" {
				p.Deps.Resume.File = file
			}
			cfg.Project = p
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg.Quit = stop
	var restart atomic.Bool
	if o.native {
		cfg.Updater = webUpdater(func() {
			restart.Store(true)
			stop()
		})
	} else {
		cfg.Updater = webUpdater(nil)
	}
	srv, err := web.New(cfg)
	if err != nil {
		return err
	}
	defer srv.Close()
	l, err := web.Listen(o.port)
	if err != nil {
		return err
	}
	url := srv.URL(l)
	fmt.Fprintln(os.Stderr, cmdName+":", url)
	if o.native {
		return serveNative(ctx, stop, &restart, srv, l, url, cfg.Log)
	}
	fmt.Fprintln(os.Stderr, cmdName+": ctrl+c quits")
	if note != "" && !o.noOpen {
		fmt.Fprintln(os.Stderr, cmdName+":", note)
	}
	if open != nil && !o.noOpen {
		go func() {
			if err := open(url); err != nil {
				fmt.Fprintln(os.Stderr, cmdName+":", err)
			}
		}()
	}
	return srv.Serve(ctx, l)
}

// serveNative serves xf web while the Mac app shows its page, on the main
// thread, until either stops: xf web's end closes the app's windows, and
// quitting the app stops xf web.
func serveNative(ctx context.Context, stop func(), restart *atomic.Bool, srv *web.Server, l net.Listener, url string, log func(string)) error {
	stopped := make(chan struct{})
	var serveErr error
	go func() {
		serveErr = srv.Serve(ctx, l)
		// Here, not in startWeb's defer: ⌘Q ends the process inside
		// AppKit once stopped closes, and startWeb never returns.
		srv.Close()
		close(stopped)
	}()
	// Brought forward from a terminal, which macOS doesn't do, and from the
	// Dock too: a privacy prompt (access to Documents) while it starts
	// takes the focus macOS would have given it.
	o := macapp.Options{URL: url, Host: l.Addr().String(), Quit: stop, Stopped: stopped, Log: log, Activate: true,
		Open: func(paths []string) ([]macapp.Page, error) {
			return openPaths(paths, func(pr session.Project, files []string) (string, string, error) {
				return srv.OpenPage(l, pr, files)
			})
		},
		Recent: func() []macapp.Recent {
			return recentProjects(rememberedProjects(), func(pr session.Project) (string, string, error) {
				return srv.OpenPage(l, pr, nil)
			})
		}}
	if !bundled() {
		// No bundle gives the Dock the icon.
		o.Icon = macapp.Icon
	}
	err := macapp.Run(o)
	stop()
	<-stopped
	if restart != nil && restart.Load() && err == nil {
		if rerr := restartNativeApp(); rerr != nil {
			return fmt.Errorf("restarting xf app: %w", rerr)
		}
	}
	return cmp.Or(err, serveErr)
}

// webAutoExit is how long xf web waits, once every browser window has
// closed, before it stops: --web-auto-exit-seconds, else the user's config
// file, read afresh so the settings page changes the next countdown, else
// the default, which is off when other devices reach xf web
// (--allow-host), as a phone's browser drops the stream when you switch
// apps.
func webAutoExit(sf *settingFlags) func() time.Duration {
	return func() time.Duration {
		l, err := sf.load("")
		if err != nil {
			l = config.Loaded{Sources: map[string]string{}}
			sf.apply(&l)
		}
		if !l.IsSet(config.KeyWebAutoExitSeconds) {
			if sf.remote {
				return 0
			}
			return config.DefaultWebAutoExitSeconds * time.Second
		}
		n, _ := strconv.Atoi(l.WebAutoExitSeconds)
		return time.Duration(max(n, 0)) * time.Second
	}
}

// webForge is how xf web reaches GitLab and GitHub for the branch's merge
// request and pipeline (ADR 0020): the tokens in tokens.json beside the
// user's config, and forgePollSeconds, read afresh before each wait so
// the settings page changes the next one.
func webForge(sf *settingFlags) *web.Forge {
	home, _ := os.UserHomeDir()
	return &web.Forge{Hosts: forge.NewStore(config.UserDir(os.Getenv, home)), Poll: func() time.Duration {
		n := config.DefaultForgePollSeconds
		if l, err := sf.load(""); err == nil && l.ForgePollSeconds != "" {
			if v, err := strconv.Atoi(l.ForgePollSeconds); err == nil {
				n = v
			}
		}
		return time.Duration(max(n, config.MinForgePollSeconds)) * time.Second
	}}
}

// webBrowser is what xf web opens its page in: --web-browser, else the
// user's config file, else the system's browser. --app makes the default
// an app window; a browser the setting names is kept. profile is the
// browser's profile to open it in, "" for the one last used.
func webBrowser(sf *settingFlags, app bool) (browser, profile string) {
	l, err := sf.load("")
	if err != nil {
		l = config.Loaded{Sources: map[string]string{}}
		sf.apply(&l)
	}
	b := l.WebBrowser
	if app && (b == "" || b == config.BrowserDefault) {
		b = config.BrowserApp
	}
	return b, l.WebBrowserProfile
}

// openWebProject connects to the engine of the project at root and makes
// what xf web needs of it.
func openWebProject(sf *settingFlags, root, name string) (*web.Project, error) {
	settings, err := sf.load(root)
	if err != nil {
		return nil, err
	}
	if name == backend.Folder {
		return openWebFolder(root, settings)
	}
	b, err := openWebBackend(name, root, settings)
	if err != nil {
		return nil, err
	}
	client, err := connect(context.Background(), root, b, nil)
	if err != nil {
		return nil, err
	}
	deps := projectDeps(root, name, b, settings, client)
	if _, ok := b.(*dbt.Backend); ok {
		deps.ColumnImpact = client.ColumnImpact
	}
	if note := skillsNotice(); note != "" {
		deps.Notice = strings.TrimPrefix(deps.Notice+"; "+note, "; ")
	}
	// The page can change the editor o opens files with, since the one
	// in $EDITOR is often a terminal editor it can't run.
	ed := newWebEditor(root, settings)
	ed.load = func() (config.Loaded, error) { return sf.load(root) }
	deps.Open = func(file string, line int) (frontend.Opening, error) {
		return editorOpener(client.ShowDocument, ed.get(), root)(file, line)
	}
	p := &web.Project{Deps: deps, Close: client.Close, Editor: ed.hook(), Warehouse: lazyClient(), Setup: webSetup(name, settings, sf.remote)}
	if d, ok := b.(*dbt.Backend); ok {
		// A dbt project may build in Databricks (ADR 0042) or Snowflake
		// (ADR 0044): xf web checks it on its warehouse when asked.
		pw := newProjectWarehouse(root, d.Target, func() (config.Loaded, error) { return sf.load(root) })
		p.Databricks = pw.webDatabricks()
		p.Snowflake = pw.webSnowflake()
	}
	if d, ok := b.(dataform.Backend); ok && d.Bin == "" {
		// Opened without the CLI (openWebBackend): the page says how to
		// install it, and compiles again once it is on PATH.
		p.InstallCLI = &web.InstallCLI{
			Name:    "dataform",
			Command: dataform.InstallCommand,
			Found: func() bool {
				_, err := resolveBin(settings)
				return err == nil
			},
			Prereq: func() *web.FixPrereq {
				if dataform.NpmFound() {
					return nil
				}
				cmd := dataform.NodeInstallCommand()
				note := "then run `" + dataform.InstallCommand + "`"
				if cmd == "" {
					note = dataform.NodeInstallHint() + ", then run `" + dataform.InstallCommand + "`"
				}
				return &web.FixPrereq{
					Why:     "dataform isn't installed — Node.js (npm) is needed first",
					Command: cmd,
					Note:    note,
					NoRun:   cmd == "",
				}
			},
		}
	}
	p.ScratchWarnGB, _ = strconv.ParseFloat(settings.ScratchWarnGB, 64)
	p.ScratchConfirmGB, _ = strconv.ParseFloat(settings.ScratchConfirmGB, 64)
	p.USDPerTiB = deps.USDPerTiB
	p.DisableDryRunPreOps = settings.DisableDryRunPreOps == "true"
	applyPageSettings(p, settings)
	keepSession(p, root, name)
	return p, nil
}

// applyPageSettings gives p the settings of the page itself: its editors,
// panes and keys.
func applyPageSettings(p *web.Project, settings config.Loaded) {
	p.SourceAutosaveMs, _ = strconv.Atoi(settings.SourceAutosaveMs)
	p.DiffStyle = settings.DiffStyle
	p.PythonLanguageServer = settings.PythonLanguageServer
	p.SqlfluffBin, p.SqlfluffConfig = settings.SqlfluffBin, settings.SqlfluffConfig
	p.AutoHidePane2 = settings.AutoHidePane2 != "false"
	p.Pane2Tab = settings.Pane2Tab
	p.PanelPosition = settings.PanelPosition
	p.WrapLines = settings.WrapLines == "true"
	p.ShowHiddenFiles = settings.ShowHiddenFiles != "false"
	p.VimMode = settings.VimMode == "true"
	p.VimKeys = vimKeys(settings.Settings)
}

// keepSession restores what xf last showed of the project at root, opened
// as name's, and saves what it shows next.
func keepSession(p *web.Project, root, name string) {
	if dir := sessionDir(); dir != "" {
		file := session.Path(dir, root)
		_ = session.Visit(file, root, name, time.Now())
		p.Deps.Resume = session.Load(file)
		p.SaveSession = func(s session.Session) {
			s.Root, s.Backend, s.LastVisited = root, name, time.Now()
			// xf serve keeps defer to prod's switch here: leave it as it is.
			s.DeferToProd = session.Load(file).DeferToProd
			if err := session.Save(file, s); err != nil {
				fmt.Fprintln(os.Stderr, "xf web: could not save the session:", err)
			}
		}
	}
}

// nvimTermEnv is what xf web's terminal tab adds to its shells'
// environment, so a neovim started there loads xf's plugin and language
// server. The plugin is installed once; when it can't be, the shells get
// nothing added.
var nvimTermEnv = sync.OnceValue(func() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil
	}
	rt, err := nvim.Install(filepath.Join(cache, "xf"))
	if err != nil {
		return nil
	}
	env, err := nvim.TermEnv(rt, []string{exe, "lsp"})
	if err != nil {
		return nil
	}
	return env
})
