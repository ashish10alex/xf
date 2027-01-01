//go:build darwin

package macapp

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// AppKit and WebKit are reached through the Objective-C runtime with
// purego, so xf still builds with CGO_ENABLED=0 and cross-compiles from
// any OS. Every call here runs on the main thread: Run is called on it
// (the main goroutine is locked to it), AppKit calls the delegate there,
// and other goroutines hand work over with onMain.

type nsPoint struct{ X, Y float64 }
type nsSize struct{ W, H float64 }
type nsRect struct {
	Origin nsPoint
	Size   nsSize
}

// blockLiteral is the start of an Objective-C block, enough to call one
// WebKit hands the delegate (a decision or completion handler).
type blockLiteral struct {
	isa      uintptr
	flags    int32
	reserved int32
	invoke   uintptr
}

// call runs the block with one argument.
func (b *blockLiteral) call(arg uintptr) {
	purego.SyscallN(b.invoke, uintptr(unsafe.Pointer(b)), arg)
}

func sel(name string) objc.SEL { return objc.RegisterName(name) }

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func send(id objc.ID, name string, args ...any) objc.ID {
	return id.Send(sel(name), args...)
}

func nsString(s string) objc.ID {
	return send(class("NSString"), "stringWithUTF8String:", s)
}

func goString(id objc.ID) string {
	if id == 0 {
		return ""
	}
	return objc.Send[string](id, sel("UTF8String"))
}

func responds(id objc.ID, name string) bool {
	return objc.Send[bool](id, sel("respondsToSelector:"), sel(name))
}

// AppKit's constants used here.
const (
	activationPolicyRegular = 0
	windowStyle             = 1 | 2 | 4 | 8 // titled, closable, miniaturizable, resizable
	backingBuffered         = 2
	autoresizeWidthHeight   = 2 | 16
	keyCommand              = 1 << 20
	keyShift                = 1 << 17
	keyOption               = 1 << 19
	keyControl              = 1 << 18
	terminateCancel         = 0
	terminateNow            = 1
	terminateLater          = 2
	navigationCancel        = 0
	navigationAllow         = 1
	navigationDownload      = 2
	eventApplicationDefined = 15
	collectionFullScreen    = 1 << 7
	styleMaskFullScreen     = 1 << 14
	matchStep               = 22 // about a title bar
	alertFirstButton        = 1000
	modalResponseOK         = 1
)

type app struct {
	o        Options
	ns       objc.ID // NSApplication
	delegate objc.ID // one XFDelegate for the app, its windows and web views
	config   objc.ID // the first window's WKWebViewConfiguration
	windows  map[objc.ID]objc.ID
	// closeOK are windows whose page was asked and may close; asking are
	// those whose page is being asked, so a second ⌘W asks no more.
	closeOK, asking map[objc.ID]bool
	// quitting is set once quitting is decided, so windows close unasked.
	quitting bool
	// terminating is ⌘Q (or logging out) waiting for xf web to stop,
	// which AppKit is then told to go on with.
	terminating bool
	zoom        float64
	// start is the first window's web view until the app has launched. A
	// file the app was launched to open shows there, not in a second window
	// beside the list of projects.
	start objc.ID
	// panel is File > Open…'s, while it is up.
	panel objc.ID
	// recent is what File > Open Recent lists, its items' tags the places
	// in it.
	recent []Recent

	mu    sync.Mutex
	queue []func()
}

var the *app

// onMain runs f on the main thread, soon.
func onMain(f func()) {
	the.mu.Lock()
	the.queue = append(the.queue, f)
	the.mu.Unlock()
	send(the.delegate, "performSelectorOnMainThread:withObject:waitUntilDone:", sel("xfDrain:"), objc.ID(0), false)
}

func run(o Options) error {
	for _, fw := range []string{"AppKit", "WebKit"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+fw+".framework/"+fw, purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
			return fmt.Errorf("could not load %s: %w", fw, err)
		}
	}
	if err := registerDelegate(); err != nil {
		return err
	}
	// Until [NSApp run] has its own, objects made here are released when
	// this pool drains.
	pool := send(send(class("NSAutoreleasePool"), "alloc"), "init")
	disableTextSubstitutions()
	disableKeyBindingPrefixes()
	the = &app{o: o, windows: map[objc.ID]objc.ID{}, closeOK: map[objc.ID]bool{}, asking: map[objc.ID]bool{}, zoom: savedZoom()}
	the.ns = send(class("NSApplication"), "sharedApplication")
	send(the.ns, "setActivationPolicy:", activationPolicyRegular)
	the.delegate = send(send(class("XFDelegate"), "alloc"), "init")
	send(the.ns, "setDelegate:", the.delegate)
	if len(o.Icon) > 0 {
		// Launched outside the bundle (xf app from a terminal), the Dock
		// would show a generic icon.
		data := send(class("NSData"), "dataWithBytes:length:", unsafe.Pointer(&o.Icon[0]), uint64(len(o.Icon)))
		if img := send(send(class("NSImage"), "alloc"), "initWithData:", data); img != 0 {
			send(the.ns, "setApplicationIconImage:", img)
		}
	}
	buildMenu()
	the.start = the.newWindow(o.URL, nil)
	go func() {
		<-o.Stopped
		onMain(func() {
			the.quitting = true
			if the.terminating {
				send(the.ns, "replyToApplicationShouldTerminate:", true)
				return
			}
			stopRunLoop()
		})
	}()
	send(pool, "drain")
	send(the.ns, "run")
	return nil
}

// activate brings the app and its windows to the front. Not by
// [NSApp activate], macOS 14's: macOS turns that down for an app the Dock
// started, which then opens behind the app the user was in.
func activate() {
	send(the.ns, "activateIgnoringOtherApps:", true)
}

// stopRunLoop makes [NSApp run] return, so Run does and xf web shuts down
// as after ctrl+c. stop: takes effect after the next event, hence the
// posted one.
func stopRunLoop() {
	for w := range the.windows {
		send(w, "orderOut:", objc.ID(0))
	}
	send(the.ns, "stop:", objc.ID(0))
	ev := send(class("NSEvent"), "otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:",
		uint64(eventApplicationDefined), nsPoint{}, uint64(0), float64(0), int64(0), objc.ID(0), int16(0), int64(0), int64(0))
	send(the.ns, "postEvent:atStart:", ev, true)
}

// quit stops xf web; Stopped then ends the app.
func (a *app) quit() {
	a.o.Quit()
}

func registerDelegate() error {
	var protocols []*objc.Protocol
	for _, name := range []string{"NSApplicationDelegate", "NSWindowDelegate", "WKNavigationDelegate", "WKUIDelegate", "WKScriptMessageHandler", "WKDownloadDelegate"} {
		if p := objc.GetProtocol(name); p != nil {
			protocols = append(protocols, p)
		}
	}
	_, err := objc.RegisterClass("XFDelegate", objc.GetClass("NSObject"), protocols, nil, []objc.MethodDef{
		{Cmd: sel("xfDrain:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			the.mu.Lock()
			q := the.queue
			the.queue = nil
			the.mu.Unlock()
			for _, f := range q {
				f()
			}
		}},
		{Cmd: sel("applicationDidFinishLaunching:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			the.start = 0
			// Once launched, as AppKit has it, not before [NSApp run].
			if the.o.Activate {
				activate()
			}
		}},
		{Cmd: sel("application:openURLs:"), Fn: func(self objc.ID, _ objc.SEL, _, urls objc.ID) {
			// Finder's Open With, a drop on the Dock icon, open -a. For a
			// launch by one it comes before applicationDidFinishLaunching:.
			the.openPaths(filePaths(urls))
		}},
		{Cmd: sel("applicationShouldHandleReopen:hasVisibleWindows:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID, visible bool) bool {
			if !visible && len(the.windows) == 0 {
				the.newWindow(the.o.URL, nil)
			}
			return true
		}},
		{Cmd: sel("applicationShouldTerminate:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) uint64 {
			// ⌘Q, the Dock's Quit, or logging out: once the pages have
			// no unsaved edit, or the user lets them go, xf web stops as
			// ctrl+c stops it, and AppKit ends the process after that.
			if the.quitting {
				return terminateNow
			}
			if the.terminating {
				return terminateCancel
			}
			the.terminating = true
			the.askUnsaved(the.windowList(), func(ok bool) {
				if !ok {
					the.terminating = false
					send(the.ns, "replyToApplicationShouldTerminate:", false)
					return
				}
				the.quit()
			})
			return terminateLater
		}},
		{Cmd: sel("windowShouldClose:"), Fn: func(self objc.ID, _ objc.SEL, win objc.ID) bool {
			if the.quitting || the.closeOK[win] {
				return true
			}
			if the.asking[win] {
				return false
			}
			the.asking[win] = true
			the.askUnsaved([]objc.ID{win}, func(ok bool) {
				// The window may have gone while its page was asked
				// (window.close(), quitting): it is freed then.
				if _, open := the.windows[win]; !open {
					return
				}
				delete(the.asking, win)
				if ok {
					the.closeOK[win] = true
					send(win, "performClose:", objc.ID(0))
				}
			})
			return false
		}},
		{Cmd: sel("windowWillClose:"), Fn: func(self objc.ID, _ objc.SEL, note objc.ID) {
			win := send(note, "object")
			wv, ok := the.windows[win]
			if !ok {
				return
			}
			delete(the.windows, win)
			delete(the.closeOK, win)
			delete(the.asking, win)
			// The page must go with its window: a web view kept alive
			// would hold its connection to xf web open, and xf web would
			// never see every window closed. The window itself may live a
			// moment longer (the Window menu, accessibility), so it lets go
			// of the view too.
			send(wv, "stopLoading")
			send(wv, "setNavigationDelegate:", objc.ID(0))
			send(wv, "setUIDelegate:", objc.ID(0))
			send(win, "setContentView:", objc.ID(0))
			send(wv, "release")
		}},
		{Cmd: sel("webView:decidePolicyForNavigationAction:decisionHandler:"), Fn: func(self objc.ID, _ objc.SEL, wv, action objc.ID, handler *blockLiteral) {
			if objc.Send[bool](action, sel("shouldPerformDownload")) {
				handler.call(navigationDownload)
				return
			}
			u := goString(send(send(send(action, "request"), "URL"), "absoluteString"))
			frame := send(action, "targetFrame")
			if frame != 0 && !objc.Send[bool](frame, sel("isMainFrame")) {
				handler.call(navigationAllow)
				return
			}
			if the.outside(u) {
				the.openOutside(u)
				handler.call(navigationCancel)
				return
			}
			handler.call(navigationAllow)
		}},
		{Cmd: sel("webView:decidePolicyForNavigationResponse:decisionHandler:"), Fn: func(self objc.ID, _ objc.SEL, wv, resp objc.ID, handler *blockLiteral) {
			if objc.Send[bool](resp, sel("isForMainFrame")) && !objc.Send[bool](resp, sel("canShowMIMEType")) {
				handler.call(navigationDownload)
				return
			}
			handler.call(navigationAllow)
		}},
		{Cmd: sel("webView:navigationAction:didBecomeDownload:"), Fn: func(self objc.ID, _ objc.SEL, _, _, dl objc.ID) {
			send(dl, "setDelegate:", self)
		}},
		{Cmd: sel("webView:navigationResponse:didBecomeDownload:"), Fn: func(self objc.ID, _ objc.SEL, _, _, dl objc.ID) {
			send(dl, "setDelegate:", self)
		}},
		{Cmd: sel("download:decideDestinationUsingResponse:suggestedFilename:completionHandler:"), Fn: func(self objc.ID, _ objc.SEL, _, _, name objc.ID, handler *blockLiteral) {
			p := ""
			if home, err := os.UserHomeDir(); err == nil {
				p = downloadPath(filepath.Join(home, "Downloads"), goString(name))
			}
			if p == "" {
				handler.call(0)
				return
			}
			handler.call(uintptr(send(class("NSURL"), "fileURLWithPath:", nsString(p))))
		}},
		{Cmd: sel("downloadDidFinish:"), Fn: func(self objc.ID, _ objc.SEL, dl objc.ID) {
			// The Downloads stack in the Dock bounces, as for a browser's.
			p := send(send(dl, "progress"), "fileURL")
			if p != 0 {
				center := send(class("NSDistributedNotificationCenter"), "defaultCenter")
				send(center, "postNotificationName:object:", nsString("com.apple.DownloadFileFinished"), send(p, "path"))
			}
		}},
		{Cmd: sel("download:didFailWithError:resumeData:"), Fn: func(self objc.ID, _ objc.SEL, _, err, _ objc.ID) {
			the.log("download failed: " + goString(send(err, "localizedDescription")))
		}},
		{Cmd: sel("webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:"), Fn: func(self objc.ID, _ objc.SEL, wv, cfg, action, features objc.ID) objc.ID {
			// window.open: a page of xf web gets a window of its own, as
			// a tab or a popped-out Scratch does in a browser; anything
			// else goes to the system's browser.
			u := goString(send(send(send(action, "request"), "URL"), "absoluteString"))
			if the.outside(u) {
				the.openOutside(u)
				return 0
			}
			return the.newWindow("", &opened{opener: the.windowOf(wv), config: cfg, features: features})
		}},
		{Cmd: sel("webViewDidClose:"), Fn: func(self objc.ID, _ objc.SEL, wv objc.ID) {
			if win := the.windowOf(wv); win != 0 {
				the.closeOK[win] = true
				send(win, "close")
			}
		}},
		{Cmd: sel("webViewWebContentProcessDidTerminate:"), Fn: func(self objc.ID, _ objc.SEL, wv objc.ID) {
			send(wv, "reload")
		}},
		{Cmd: sel("webView:didFinishNavigation:"), Fn: func(self objc.ID, _ objc.SEL, wv, _ objc.ID) {
			the.setTitle(wv, goString(send(wv, "title")))
		}},
		{Cmd: sel("userContentController:didReceiveScriptMessage:"), Fn: func(self objc.ID, _ objc.SEL, _, msg objc.ID) {
			if goString(send(msg, "name")) == "xfFocus" {
				// Another window asked this page to come forward (see
				// windows.js); WebKit's window.focus() can't raise it.
				the.bringForward(send(msg, "webView"))
				return
			}
			// The title script (titleScript) says each new title.
			body := send(msg, "body")
			if body != 0 && objc.Send[bool](body, sel("isKindOfClass:"), class("NSString")) {
				the.setTitle(send(msg, "webView"), goString(body))
			}
		}},
		{Cmd: sel("xfNewWindow:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			the.newWindow(the.o.URL, nil)
		}},
		{Cmd: sel("xfOpen:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			the.choose()
		}},
		{Cmd: sel("xfOpenRecent:"), Fn: func(self objc.ID, _ objc.SEL, mi objc.ID) {
			the.openRecent(int(objc.Send[int64](mi, sel("tag"))))
		}},
		{Cmd: sel("menuNeedsUpdate:"), Fn: func(self objc.ID, _ objc.SEL, menu objc.ID) {
			// Open Recent, the only menu with a delegate, is about to show.
			the.recent = nil
			if the.o.Recent != nil {
				the.recent = the.o.Recent()
			}
			fillRecent(menu, the.recent, self)
		}},
		{Cmd: sel("menuHasKeyEquivalent:forEvent:target:action:"), Fn: func(self objc.ID, _ objc.SEL, _, _ objc.ID, _, _ unsafe.Pointer) bool {
			// Else AppKit fills Open Recent at each ⌘ key it looks up.
			return false
		}},
		{Cmd: sel("xfCheckUpdates:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			the.checkUpdates()
		}},
		{Cmd: sel("xfReload:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			if wv := the.keyWebView(); wv != 0 {
				send(wv, "reload")
			}
		}},
		{Cmd: sel("xfZoomIn:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) { the.setZoom(the.zoom * 1.1) }},
		{Cmd: sel("xfZoomOut:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) { the.setZoom(the.zoom / 1.1) }},
		{Cmd: sel("xfZoomReset:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) { the.setZoom(1) }},
		{Cmd: sel("xfFind:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) { the.find("open") }},
		{Cmd: sel("xfFindNext:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) { the.find("next") }},
		{Cmd: sel("xfFindPrev:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) { the.find("prev") }},
		{Cmd: sel("xfFindSelection:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) { the.find("selection") }},
	})
	if err != nil {
		return err
	}
	// A key the page lets through (one it has no binding for, or one it
	// acts on without preventDefault, such as Escape or an arrow key)
	// goes back up AppKit's responder chain, and at its end NSWindow's
	// noResponderFor: plays the alert sound. The page is the whole
	// window, so a key it lets go of is not a mistake to beep at.
	_, err = objc.RegisterClass("XFWindow", objc.GetClass("NSWindow"), nil, nil, []objc.MethodDef{
		{Cmd: sel("noResponderFor:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.SEL) {}},
	})
	return err
}

func (a *app) log(line string) {
	if a.o.Log != nil {
		a.o.Log(line)
	}
}

// outside reports whether u leaves xf web (see outside).
func (a *app) outside(u string) bool { return outside(a.o.Host, u) }

func (a *app) openOutside(u string) {
	nu := send(class("NSURL"), "URLWithString:", nsString(u))
	if nu != 0 {
		send(send(class("NSWorkspace"), "sharedWorkspace"), "openURL:", nu)
	}
}

func (a *app) windowList() []objc.ID {
	out := make([]objc.ID, 0, len(a.windows))
	for w := range a.windows {
		out = append(out, w)
	}
	return out
}

func (a *app) windowOf(wv objc.ID) objc.ID {
	for w, v := range a.windows {
		if v == wv {
			return w
		}
	}
	return 0
}

func (a *app) keyWebView() objc.ID {
	return a.windows[send(a.ns, "keyWindow")]
}

// checkUpdates opens Settings and checks for updates in the active window
// (or opens a new window onto the update check if all windows are closed).
func (a *app) checkUpdates() {
	wv := a.keyWebView()
	if wv == 0 {
		for win, v := range a.windows {
			send(win, "makeKeyAndOrderFront:", objc.ID(0))
			wv = v
			break
		}
	}
	if wv == 0 {
		a.newWindow(a.o.URL+"#check-updates", nil)
		return
	}
	send(wv, "evaluateJavaScript:completionHandler:", nsString("window.xfCheckUpdates && window.xfCheckUpdates()"), objc.ID(0))
}

// bringForward raises wv's window, restored if it was minimized, and
// makes it the key window.
func (a *app) bringForward(wv objc.ID) {
	win := a.windowOf(wv)
	if win == 0 {
		return
	}
	if objc.Send[bool](win, sel("isMiniaturized")) {
		send(win, "deminiaturize:", objc.ID(0))
	}
	send(win, "makeKeyAndOrderFront:", objc.ID(0))
	activate()
}

// openPaths shows the files and folders at paths, each project's in one
// window.
func (a *app) openPaths(paths []string) {
	if len(paths) == 0 || a.o.Open == nil {
		return
	}
	a.show(0, func() ([]Page, error) { return a.o.Open(paths) })
}

// choose is File > Open…: the system's panel for files and folders, which
// open as Finder's Open With opens them. The panel isn't modal, as xf web
// stopping under a modal one would end the panel, not the app.
func (a *app) choose() {
	if a.o.Open == nil {
		return
	}
	if a.panel != 0 {
		send(a.panel, "makeKeyAndOrderFront:", objc.ID(0))
		return
	}
	from := a.keyWebView() // before the panel is the key window
	if len(a.windows) == 0 {
		// Else xf web would stop by itself while the user looks for a folder.
		from = a.newWindow(a.o.URL, nil)
	}
	a.panel = send(send(class("NSOpenPanel"), "openPanel"), "retain")
	send(a.panel, "setCanChooseFiles:", true)
	send(a.panel, "setCanChooseDirectories:", true)
	send(a.panel, "setAllowsMultipleSelection:", true)
	send(a.panel, "setMessage:", nsString("Open a project, a folder or files"))
	block := objc.NewBlock(func(_ objc.Block, response int64) {
		var paths []string
		if response == modalResponseOK {
			paths = filePaths(send(a.panel, "URLs"))
		}
		send(a.panel, "autorelease")
		a.panel = 0
		if len(paths) > 0 {
			a.show(from, func() ([]Page, error) { return a.o.Open(paths) })
		}
	})
	send(a.panel, "beginWithCompletionHandler:", block)
	block.Release()
}

// openRecent opens the project at i of File > Open Recent.
func (a *app) openRecent(i int) {
	if i < 0 || i >= len(a.recent) {
		return
	}
	open := a.recent[i].Open
	a.show(a.keyWebView(), func() ([]Page, error) {
		p, err := open()
		if err != nil {
			return nil, err
		}
		return []Page{p}, nil
	})
}

// filePaths are the paths of the files among urls, an NSArray of NSURL.
func filePaths(urls objc.ID) []string {
	var paths []string
	for i := range objc.Send[uint64](urls, sel("count")) {
		if u := send(urls, "objectAtIndex:", i); objc.Send[bool](u, sel("isFileURL")) {
			paths = append(paths, goString(send(u, "path")))
		}
	}
	return paths
}

// show shows the pages open opens, off the main thread, each in the window
// already on its project, else a new one. from, when not 0, is the web view
// the user opened them from: on the list of projects, it goes to the first
// page itself.
func (a *app) show(from objc.ID, open func() ([]Page, error)) {
	start := a.start
	a.start = 0
	go func() {
		pages, err := open()
		onMain(func() {
			if a.quitting || a.terminating {
				return
			}
			for i, p := range pages {
				if i > 0 {
					from = 0
				}
				if start != 0 && a.windowOf(start) != 0 {
					load(start, p.URL)
					a.bringForward(start)
					start = 0
					continue
				}
				views := make([]objc.ID, 0, len(a.windows))
				key := a.keyWebView()
				if key != 0 {
					views = append(views, key)
				}
				for _, wv := range a.windows {
					if wv != key {
						views = append(views, wv)
					}
				}
				a.showIn(views, from, p)
			}
			if err != nil {
				a.log("open: " + err.Error())
				warn("xf couldn't open everything it was given", err.Error())
			}
		})
	}()
}

// showIn shows p in the first of views whose page takes it, else in from
// if that is on the list of projects, else in a new window.
func (a *app) showIn(views []objc.ID, from objc.ID, p Page) {
	for len(views) > 0 && a.windowOf(views[0]) == 0 {
		views = views[1:] // closed meanwhile
	}
	if len(views) == 0 {
		if from != 0 && a.windowOf(from) != 0 {
			a.ask(from, openProjectJS(p), func() { a.showIn(nil, 0, p) })
			return
		}
		a.newWindow(p.URL, nil)
		activate()
		return
	}
	a.ask(views[0], openFilesJS(p), func() { a.showIn(views[1:], from, p) })
}

// ask runs js in wv's page and brings its window forward when that is
// true, else calls no.
func (a *app) ask(wv objc.ID, js string, no func()) {
	block := objc.NewBlock(func(_ objc.Block, result, _ objc.ID) {
		if result != 0 && responds(result, "boolValue") && objc.Send[bool](result, sel("boolValue")) {
			a.bringForward(wv)
			return
		}
		no()
	})
	send(wv, "evaluateJavaScript:completionHandler:", nsString(js), block)
	block.Release()
}

func warn(title, text string) {
	alert := send(send(class("NSAlert"), "alloc"), "init")
	send(alert, "setMessageText:", nsString(title))
	send(alert, "setInformativeText:", nsString(text))
	objc.Send[int64](alert, sel("runModal"))
	send(alert, "release")
}

func (a *app) setTitle(wv objc.ID, title string) {
	if win := a.windowOf(wv); win != 0 && title != "" {
		send(win, "setTitle:", nsString(title))
	}
}

// find forwards an Edit → Find menu action (⌘F, ⌘G, ⇧⌘G, ⌘E) to the
// active window's page, which opens and drives the window-wide find HUD.
func (a *app) find(action string) {
	if wv := a.keyWebView(); wv != 0 {
		js := fmt.Sprintf("window.xfFind && window.xfFind(%q)", action)
		send(wv, "evaluateJavaScript:completionHandler:", nsString(js), objc.ID(0))
	}
}

// setZoom zooms every window's page, as a browser's ⌘+ does for a site,
// and keeps it for the next start.
func (a *app) setZoom(z float64) {
	z = max(0.5, min(z, 3))
	if z > 0.97 && z < 1.03 {
		z = 1
	}
	a.zoom = z
	for _, wv := range a.windows {
		if responds(wv, "setPageZoom:") {
			send(wv, "setPageZoom:", z)
		}
	}
	defaults := send(class("NSUserDefaults"), "standardUserDefaults")
	send(defaults, "setDouble:forKey:", z, nsString("xfPageZoom"))
}

// textSubstitutionDefaults are macOS WebKit and AppKit defaults that drive
// automatic spelling correction, capitalization, quotes, dashes, text
// replacement and inline predictions. xf's inputs hold code, identifiers and
// file paths, so none of those belong in its WKWebView.
var textSubstitutionDefaults = []string{
	"WebAutomaticSpellingCorrectionEnabled",
	"WebContinuousSpellCheckingEnabled",
	"WebAutomaticTextReplacementEnabled",
	"WebAutomaticQuoteSubstitutionEnabled",
	"WebAutomaticDashSubstitutionEnabled",
	"NSAutomaticSpellingCorrectionEnabled",
	"NSAutomaticCapitalizationEnabled",
	"NSAutomaticQuoteSubstitutionEnabled",
	"NSAutomaticDashSubstitutionEnabled",
	"NSAutomaticPeriodSubstitutionEnabled",
	"NSAutomaticTextCompletionEnabled",
	"NSAutomaticInlinePredictionEnabled",
}

// disableTextSubstitutions writes false to xf's application defaults domain
// (which beats macOS's NSGlobalDomain keyboard settings) before the first
// WKWebView is created.
func disableTextSubstitutions() {
	disableTextSubstitutionsOn(send(class("NSUserDefaults"), "standardUserDefaults"))
}

func disableTextSubstitutionsOn(defaults objc.ID) {
	if defaults == 0 {
		return
	}
	for _, k := range textSubstitutionDefaults {
		send(defaults, "setBool:forKey:", false, nsString(k))
	}
}

// keyBindingPrefixDefaults are AppKit's Emacs-style key-binding prefixes.
// NSQuotedKeystrokeBinding defaults to ^q (ctrl+q): when WKWebView runs
// AppKit's NSTextInputContext on ctrl+q, it arms quoted-insert mode even
// if JS calls preventDefault, causing a subsequent un-prevented Escape in
// an editor to insert literal U+001B characters. NSRepeatCountBinding has
// no AppKit default, but users who bind it globally (commonly to ^u) would
// collide with vim's ctrl+u half-page up. Setting both to "" in xf's
// defaults domain disables them before NSApplication starts.
var keyBindingPrefixDefaults = []string{
	"NSQuotedKeystrokeBinding",
	"NSRepeatCountBinding",
}

func disableKeyBindingPrefixes() {
	disableKeyBindingPrefixesOn(send(class("NSUserDefaults"), "standardUserDefaults"))
}

func disableKeyBindingPrefixesOn(defaults objc.ID) {
	if defaults == 0 {
		return
	}
	empty := nsString("")
	for _, k := range keyBindingPrefixDefaults {
		send(defaults, "setObject:forKey:", empty, nsString(k))
	}
}

func savedZoom() float64 {
	defaults := objc.ID(objc.GetClass("NSUserDefaults"))
	if defaults == 0 {
		return 1
	}
	z := objc.Send[float64](send(defaults, "standardUserDefaults"), sel("doubleForKey:"), nsString("xfPageZoom"))
	if z < 0.5 || z > 3 {
		return 1
	}
	return z
}

// unsavedCheck asks the page whether leaving it would lose an edit: it
// fires the page's own beforeunload listeners (the source pane's and the
// settings page's), which cancel the event when there is one.
const unsavedCheck = `(() => { const e = new Event('beforeunload', { cancelable: true }); window.dispatchEvent(e); return e.defaultPrevented; })()`

// askUnsaved asks the pages of wins whether any has an unsaved edit, and
// when one does, the user whether to lose it; done gets whether to go on.
func (a *app) askUnsaved(wins []objc.ID, done func(ok bool)) {
	var views []objc.ID
	for _, w := range wins {
		if wv := a.windows[w]; wv != 0 {
			views = append(views, wv)
		}
	}
	if len(views) == 0 {
		done(true)
		return
	}
	left, dirty := len(views), false
	for _, wv := range views {
		block := objc.NewBlock(func(_ objc.Block, result, _ objc.ID) {
			if result != 0 && responds(result, "boolValue") && objc.Send[bool](result, sel("boolValue")) {
				dirty = true
			}
			if left--; left == 0 {
				done(!dirty || confirmLose())
			}
		})
		send(wv, "evaluateJavaScript:completionHandler:", nsString(unsavedCheck), block)
		block.Release()
	}
}

func confirmLose() bool {
	alert := send(send(class("NSAlert"), "alloc"), "init")
	send(alert, "setMessageText:", nsString("Discard unsaved changes?"))
	send(alert, "setInformativeText:", nsString("A file or setting in xf has changes that are not saved."))
	send(alert, "addButtonWithTitle:", nsString("Cancel"))
	send(alert, "addButtonWithTitle:", nsString("Discard"))
	r := objc.Send[int64](alert, sel("runModal"))
	send(alert, "release")
	return r == alertFirstButton+1
}

// opened is a window a page opened: the window that page is in, WebKit's
// configuration for the new one, which it must have, and the size and place
// the page asked for.
type opened struct {
	opener, config, features objc.ID
}

// titleScript tells the app each title the page sets, for its window's
// title bar and the Window menu.
const titleScript = `window.xfApp = true;
addEventListener('DOMContentLoaded', () => {
  const say = () => window.webkit.messageHandlers.xfTitle.postMessage(document.title);
  const t = document.querySelector('title') || document.head.appendChild(document.createElement('title'));
  new MutationObserver(say).observe(t, { childList: true, characterData: true, subtree: true });
  say();
});`

func (a *app) newConfig() objc.ID {
	cfg := send(send(class("WKWebViewConfiguration"), "alloc"), "init")
	ucc := send(cfg, "userContentController")
	script := send(send(class("WKUserScript"), "alloc"), "initWithSource:injectionTime:forMainFrameOnly:", nsString(titleScript), int64(0), true)
	send(ucc, "addUserScript:", script)
	send(ucc, "addScriptMessageHandler:name:", a.delegate, nsString("xfTitle"))
	send(ucc, "addScriptMessageHandler:name:", a.delegate, nsString("xfFocus"))
	send(cfg, "setApplicationNameForUserAgent:", nsString("xf"))
	prefs := send(cfg, "preferences")
	send(prefs, "setJavaScriptCanOpenWindowsAutomatically:", true)
	if responds(prefs, "setElementFullscreenEnabled:") {
		send(prefs, "setElementFullscreenEnabled:", true)
	}
	return cfg
}

// newWindow opens a window on u, or for a page's window.open, the window
// WebKit loads itself. It returns the window's web view.
func (a *app) newWindow(u string, from *opened) objc.ID {
	screen := send(class("NSScreen"), "mainScreen")
	if screen == 0 {
		// No screen has the keys (asleep, or being set up): the first.
		screen = send(send(class("NSScreen"), "screens"), "firstObject")
	}
	vis, full := nsRect{Size: nsSize{W: 1440, H: 900}}, nsRect{Size: nsSize{W: 1440, H: 900}}
	if screen != 0 {
		vis = objc.Send[nsRect](screen, sel("visibleFrame"))
		full = objc.Send[nsRect](screen, sel("frame"))
	}
	frame := vis
	cfg := objc.ID(0)
	fullScreen := false
	if from != nil {
		cfg = from.config
		if from.opener != 0 && !asksSize(from.features) {
			frame, fullScreen = likeOpener(from.opener, vis)
		} else {
			frame = popupFrame(from.features, vis, full)
		}
	} else {
		if a.config == 0 {
			a.config = a.newConfig()
		}
		cfg = a.config
	}
	win := send(send(class("XFWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:", frame, uint64(windowStyle), uint64(backingBuffered), false)
	send(win, "setReleasedWhenClosed:", true)
	send(win, "setDelegate:", a.delegate)
	send(win, "setTitle:", nsString("xf"))
	send(win, "setCollectionBehavior:", uint64(collectionFullScreen))
	send(win, "setTabbingMode:", int64(2)) // windows, never merged into tabs
	if from == nil && len(a.windows) == 0 {
		// The first window opens where the last one was left.
		send(win, "setFrameAutosaveName:", nsString("xf"))
	} else if from == nil {
		// cascadeTopLeftFromPoint: puts the window's top left at the
		// point and returns the next, a step down and right: from the
		// window with the keys, the new one goes a step on from it.
		start := topLeft(objc.Send[nsRect](win, sel("frame")))
		if key := send(a.ns, "keyWindow"); key != 0 {
			start = topLeft(objc.Send[nsRect](key, sel("frame")))
		}
		next := objc.Send[nsPoint](win, sel("cascadeTopLeftFromPoint:"), start)
		objc.Send[nsPoint](win, sel("cascadeTopLeftFromPoint:"), next)
	}
	wv := send(send(class("WKWebView"), "alloc"), "initWithFrame:configuration:", nsRect{Size: frame.Size}, cfg)
	send(wv, "setAutoresizingMask:", uint64(autoresizeWidthHeight))
	send(wv, "setNavigationDelegate:", a.delegate)
	send(wv, "setUIDelegate:", a.delegate)
	if responds(wv, "setInspectable:") {
		send(wv, "setInspectable:", true)
	}
	if responds(wv, "setPageZoom:") && a.zoom != 1 {
		send(wv, "setPageZoom:", a.zoom)
	}
	send(wv, "setAllowsMagnification:", false)
	// Until the page draws, the window's own background shows (dark in
	// dark mode), not WebKit's white.
	send(wv, "setValue:forKey:", send(class("NSNumber"), "numberWithBool:", false), nsString("drawsBackground"))
	send(win, "setContentView:", wv)
	a.windows[win] = wv
	if u != "" {
		load(wv, u)
	}
	send(win, "makeKeyAndOrderFront:", objc.ID(0))
	if fullScreen && !isFullScreen(win) {
		send(win, "toggleFullScreen:", objc.ID(0))
	}
	return wv
}

func load(wv objc.ID, u string) {
	req := send(class("NSURLRequest"), "requestWithURL:", send(class("NSURL"), "URLWithString:", nsString(u)))
	send(wv, "loadRequest:", req)
}

func isFullScreen(win objc.ID) bool {
	return objc.Send[uint64](win, sel("styleMask"))&styleMaskFullScreen != 0
}

// likeOpener is the content rectangle of a window that matches opener, and
// whether it goes full screen as opener is. Left full screen, it fills the
// screen: AppKit doesn't say what size opener goes back to.
func likeOpener(opener objc.ID, vis nsRect) (nsRect, bool) {
	if screen := send(opener, "screen"); screen != 0 {
		vis = objc.Send[nsRect](screen, sel("visibleFrame"))
	}
	frame, fullScreen := vis, isFullScreen(opener)
	if !fullScreen {
		frame = matchFrame(objc.Send[nsRect](opener, sel("frame")), vis)
	}
	return objc.Send[nsRect](class("NSWindow"), sel("contentRectForFrameRect:styleMask:"), frame, uint64(windowStyle)), fullScreen
}

// matchFrame is opener's size, a step down and right of it so both show,
// or less where the screen has no room: over a window that fills the
// screen, the new one covers it.
func matchFrame(opener, vis nsRect) nsRect {
	right := vis.Origin.X + vis.Size.W - (opener.Origin.X + opener.Size.W)
	below := opener.Origin.Y - vis.Origin.Y
	opener.Origin.X += min(max(right, 0), matchStep)
	opener.Origin.Y -= min(max(below, 0), matchStep)
	return opener
}

// asksSize is whether window.open's features name a size.
func asksSize(features objc.ID) bool {
	return features != 0 && (send(features, "width") != 0 || send(features, "height") != 0)
}

func topLeft(r nsRect) nsPoint {
	return nsPoint{X: r.Origin.X, Y: r.Origin.Y + r.Size.H}
}

// popupFrame is where a window goes whose page asked for a size: that size
// and place (window.open's features, top-left based), else a window
// a little smaller than the screen. AppKit's y runs up from the bottom.
func popupFrame(features objc.ID, vis, full nsRect) nsRect {
	num := func(name string) (float64, bool) {
		if features == 0 {
			return 0, false
		}
		n := send(features, name)
		if n == 0 {
			return 0, false
		}
		return objc.Send[float64](n, sel("doubleValue")), true
	}
	r := nsRect{Size: nsSize{W: vis.Size.W * 0.8, H: vis.Size.H * 0.8}}
	if w, ok := num("width"); ok && w > 100 {
		r.Size.W = w
	}
	if h, ok := num("height"); ok && h > 100 {
		r.Size.H = h
	}
	r.Origin.X = vis.Origin.X + (vis.Size.W-r.Size.W)/2
	r.Origin.Y = vis.Origin.Y + (vis.Size.H-r.Size.H)/2
	if x, ok := num("x"); ok {
		r.Origin.X = x
	}
	if y, ok := num("y"); ok {
		r.Origin.Y = full.Size.H - y - r.Size.H
	}
	return r
}

// ---- the menu bar ----

type item struct {
	title, action, key string
	mods               uint64
	target             bool // sent to the delegate, not along the responder chain
}

var sep = item{}

func buildMenu() {
	bar, win := makeMenuBar(the.delegate)
	send(the.ns, "setMainMenu:", bar)
	send(the.ns, "setWindowsMenu:", win)
}

func makeMenuBar(delegate objc.ID) (bar, win objc.ID) {
	bar = newMenu("")
	addSubmenu(bar, "xf", []item{
		{title: "About xf", action: "orderFrontStandardAboutPanel:"},
		{title: "Check for Updates…", action: "xfCheckUpdates:", target: true},
		sep,
		{title: "Hide xf", action: "hide:", key: "h", mods: keyCommand},
		{title: "Hide Others", action: "hideOtherApplications:", key: "h", mods: keyCommand | keyOption},
		{title: "Show All", action: "unhideAllApplications:"},
		sep,
		{title: "Quit xf", action: "terminate:", key: "q", mods: keyCommand},
	}, delegate)
	file := addSubmenu(bar, "File", []item{
		{title: "New Window", action: "xfNewWindow:", key: "n", mods: keyCommand, target: true},
		{title: "Open…", action: "xfOpen:", key: "o", mods: keyCommand, target: true},
		sep,
		{title: "Close Window", action: "performClose:", key: "w", mods: keyCommand},
	}, delegate)
	recent := insertSubmenu(file, 2, "Open Recent")
	send(recent, "setDelegate:", delegate) // fills it as it opens
	// The Edit menu is what gives a web view's boxes ⌘C, ⌘V, ⌘X and ⌘A
	// when the page leaves those keys alone, and Find gives WKWebView
	// the in-page search (⌘F, ⌘G, ⇧⌘G, ⌘E) a browser would provide.
	edit := addSubmenu(bar, "Edit", []item{
		{title: "Undo", action: "undo:", key: "z", mods: keyCommand},
		{title: "Redo", action: "redo:", key: "z", mods: keyCommand | keyShift},
		sep,
		{title: "Cut", action: "cut:", key: "x", mods: keyCommand},
		{title: "Copy", action: "copy:", key: "c", mods: keyCommand},
		{title: "Paste", action: "paste:", key: "v", mods: keyCommand},
		{title: "Select All", action: "selectAll:", key: "a", mods: keyCommand},
		sep,
	}, delegate)
	addSubmenu(edit, "Find", []item{
		{title: "Find…", action: "xfFind:", key: "f", mods: keyCommand, target: true},
		{title: "Find Next", action: "xfFindNext:", key: "g", mods: keyCommand, target: true},
		{title: "Find Previous", action: "xfFindPrev:", key: "g", mods: keyCommand | keyShift, target: true},
		{title: "Use Selection for Find", action: "xfFindSelection:", key: "e", mods: keyCommand, target: true},
	}, delegate)
	addSubmenu(bar, "View", []item{
		{title: "Reload Page", action: "xfReload:", key: "r", mods: keyCommand, target: true},
		sep,
		{title: "Actual Size", action: "xfZoomReset:", key: "0", mods: keyCommand, target: true},
		{title: "Zoom In", action: "xfZoomIn:", key: "=", mods: keyCommand, target: true},
		{title: "Zoom Out", action: "xfZoomOut:", key: "-", mods: keyCommand, target: true},
		sep,
		{title: "Enter Full Screen", action: "toggleFullScreen:", key: "f", mods: keyCommand | keyControl},
	}, delegate)
	win = addSubmenu(bar, "Window", []item{
		{title: "Minimize", action: "performMiniaturize:", key: "m", mods: keyCommand},
		{title: "Zoom", action: "performZoom:"},
		sep,
		{title: "Bring All to Front", action: "arrangeInFront:"},
	}, delegate)
	return bar, win
}

func newMenu(title string) objc.ID {
	m := send(send(class("NSMenu"), "alloc"), "initWithTitle:", nsString(title))
	return m
}

// insertSubmenu puts an empty menu in menu at place at.
func insertSubmenu(menu objc.ID, at int64, title string) objc.ID {
	top := newItem(title, 0, "")
	sub := newMenu(title)
	send(top, "setSubmenu:", sub)
	send(menu, "insertItem:atIndex:", top, at)
	return sub
}

func newItem(title string, action objc.SEL, key string) objc.ID {
	return send(send(class("NSMenuItem"), "alloc"), "initWithTitle:action:keyEquivalent:", nsString(title), action, nsString(key))
}

// fillRecent makes recent what menu lists, each item tagged with its place.
func fillRecent(menu objc.ID, recent []Recent, delegate objc.ID) {
	send(menu, "removeAllItems")
	add := func(mi objc.ID) {
		send(menu, "addItem:", mi)
		send(mi, "release") // the menu's now
	}
	if len(recent) == 0 {
		add(newItem("No Recent Projects", 0, "")) // no action: dimmed
		return
	}
	for i, r := range recent {
		mi := newItem(r.Title, sel("xfOpenRecent:"), "")
		send(mi, "setTarget:", delegate)
		send(mi, "setTag:", int64(i))
		add(mi)
	}
}

func addSubmenu(bar objc.ID, title string, items []item, delegate objc.ID) objc.ID {
	sub := insertSubmenu(bar, objc.Send[int64](bar, sel("numberOfItems")), title)
	for _, it := range items {
		if it == sep {
			send(sub, "addItem:", send(class("NSMenuItem"), "separatorItem"))
			continue
		}
		mi := newItem(it.title, sel(it.action), it.key)
		if it.key != "" {
			send(mi, "setKeyEquivalentModifierMask:", it.mods)
		}
		if it.target {
			send(mi, "setTarget:", delegate)
		}
		send(sub, "addItem:", mi)
	}
	return sub
}
