package web

// The terminal tab: an open project's shells, each on a pseudo-terminal
// the server owns, so it outlives a reload. A project has one until a
// page asks for another; the tab shows each as a tab of its own. A
// shell's output reaches pages over a WebSocket of its own (binary
// frames, not the event stream's JSON), led by the last termRingSize
// bytes so a page that connects late sees the screen as it is. Keys and
// sizes come as POSTs, each naming its shell by id; id 0 is the first.

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/toolpath"
)

// termRingSize is how much of the shell's latest output a page that
// connects is sent first.
const termRingSize = 128 << 10

// termExited is written to the terminal when its shell ends.
const termExited = "\r\n\x1b[2m[process exited · press enter to restart]\x1b[0m\r\n"

// terminal is one of a project's shells. mu guards every field but the
// first six.
type terminal struct {
	id  int
	dir string
	// env is added to the shell's environment (Config.TermEnv); nil adds
	// nothing.
	env func() []string
	// idle is told, with no lock held, each time the shell shows output
	// while no command runs (its prompt, once one has ended), and when it
	// exits; nil tells no one.
	idle func()
	// named is told, with no lock held, each time name changes; nil
	// tells no one.
	named func()
	// ended is told, with no lock held, once a command that ran in the shell
	// has ended; nil tells no one.
	ended func()

	mu sync.Mutex
	// ran is set while a command runs, as last seen.
	ran bool
	// name is what the shell's tab is called: the command running, else
	// the shell's own name; "" before it starts and once it ends.
	name    string
	pty     *os.File
	cmd     *exec.Cmd
	running bool
	// path is the PATH the shell was given (see stale). editor says the
	// shell is one whose prompt can be told from its startup (lineEditors),
	// and prompted that it has been at its prompt.
	path             string
	editor, prompted bool
	started          bool // once a shell has started, a new one waits for enter
	closed           bool
	ring             []byte
	// output is when the shell last showed something.
	output time.Time
	subs   map[chan []byte]struct{}
	rows   uint16
	cols   uint16
}

func newTerminal(dir string, env func() []string, idle func()) *terminal {
	return &terminal{dir: dir, env: env, idle: idle, subs: map[chan []byte]struct{}{}, rows: 24, cols: 80}
}

var errTermClosed = errors.New("the project is closed")

// startLocked starts a shell unless one is running.
func (t *terminal) startLocked() error {
	if t.closed {
		return errTermClosed
	}
	if t.running {
		return nil
	}
	var env []string
	if t.env != nil {
		env = t.env()
	}
	path := toolpath.Path()
	m, cmd, err := startShell(t.dir, env, t.rows, t.cols)
	if err != nil {
		return err
	}
	t.pty, t.cmd, t.running, t.started = m, cmd, true, true
	t.path, t.editor, t.prompted = path, lineEditors[filepath.Base(os.Getenv("SHELL"))], false
	go t.pump(m, cmd)
	return nil
}

// stale says the shell started before toolpath.Refresh found the folders it
// has now, so it can't run what was installed there.
func (t *terminal) stale() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running && t.path != toolpath.Path()
}

// pump sends the shell's output on until it ends.
func (t *terminal) pump(m *os.File, cmd *exec.Cmd) {
	buf := make([]byte, 32<<10)
	for {
		n, err := m.Read(buf)
		if n > 0 {
			t.mu.Lock()
			t.output = time.Now()
			t.sendLocked(append([]byte(nil), buf[:n]...))
			t.mu.Unlock()
			c := t.command()
			t.noteName(c)
			t.atPrompt() // notes the first one
			if t.idle != nil && c == "" {
				t.idle()
			}
		}
		if err != nil {
			break // EIO once the shell and all it started are gone
		}
	}
	_ = cmd.Wait()
	_ = m.Close()
	t.mu.Lock()
	if t.cmd == cmd {
		t.running, t.pty, t.cmd = false, nil, nil
		if !t.closed {
			t.sendLocked([]byte(termExited))
		}
	}
	t.mu.Unlock()
	t.noteName("")
	if t.idle != nil {
		t.idle()
	}
}

// noteName names the shell's tab after c, the command running ("" for
// none), and tells named when that changes it.
func (t *terminal) noteName(c string) {
	t.mu.Lock()
	n := c
	if n == "" && t.running {
		n = shellName(t.cmd.Process.Pid)
	}
	changed := n != t.name
	t.name = n
	ended := t.ran && c == ""
	t.ran = c != ""
	t.mu.Unlock()
	if ended && t.ended != nil {
		t.ended()
	}
	if changed && t.named != nil {
		t.named()
	}
}

// shellName is the name of the shell with pid, as its tab shows it.
func shellName(pid int) string {
	return cmp.Or(procName(pid), filepath.Base(cmp.Or(os.Getenv("SHELL"), "sh")))
}

// title is the shell's tab's name, "" for none yet.
func (t *terminal) title() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.name
}

// lastOutput is when the shell last showed something.
func (t *terminal) lastOutput() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.output
}

// command is the name of the command running in the shell, "" while the
// shell waits at its prompt or isn't running. One whose name can't be
// read is "a command".
func (t *terminal) command() string {
	t.mu.Lock()
	if !t.running {
		t.mu.Unlock()
		return ""
	}
	m, shell := t.pty, t.cmd.Process.Pid
	t.mu.Unlock()
	pgrp, ok := foreground(m)
	if !ok || pgrp == shell || pgrp <= 0 {
		return ""
	}
	return cmp.Or(procName(pgrp), "a command")
}

// lineEditors are the shells that edit the line you type themselves, so
// that the terminal's settings tell their prompt from their startup.
var lineEditors = map[string]bool{"zsh": true, "bash": true, "fish": true}

// atPrompt says the shell waits at its prompt, with no command running and,
// for the shells in lineEditors, its profile read. Another shell seems to be
// at it while it starts too.
func (t *terminal) atPrompt() bool {
	if t.command() != "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	at := t.running && (!t.editor || editsLine(t.pty))
	t.prompted = t.prompted || at
	return at
}

// busy is the command that runs in the shell, which a line typed now would
// go to: "" too for what its profile starts before the first prompt.
func (t *terminal) busy() string {
	c := t.command()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.prompted {
		return ""
	}
	return c
}

// isRunning says the shell hasn't ended and its tab is open. A command that
// ignores the hangup keeps a closed tab's terminal from ending.
func (t *terminal) isRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running && !t.closed
}

// hasEditor says the shell is one of lineEditors.
func (t *terminal) hasEditor() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.editor
}

// say shows line in the terminal, as xf's own words.
func (t *terminal) say(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sendLocked([]byte("\r\n\x1b[2m[" + line + "]\x1b[0m\r\n"))
}

// sendLocked keeps b in the ring and passes it to each page. A page too
// slow to keep up is let go: it reconnects and starts again from the ring.
func (t *terminal) sendLocked(b []byte) {
	t.ring = append(t.ring, b...)
	if over := len(t.ring) - termRingSize; over > 0 {
		t.ring = append(t.ring[:0], t.ring[over:]...)
	}
	for ch := range t.subs {
		select {
		case ch <- b:
		default:
			delete(t.subs, ch)
			close(ch)
		}
	}
}

// subscribe starts the first shell, and answers what the terminal shows
// so far and a channel of what follows, closed when the page is let go.
func (t *terminal) subscribe() ([]byte, chan []byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.started {
		if err := t.startLocked(); err != nil {
			return nil, nil, err
		}
	} else if t.closed {
		return nil, nil, errTermClosed
	}
	ch := make(chan []byte, 256)
	t.subs[ch] = struct{}{}
	return append([]byte(nil), t.ring...), ch, nil
}

func (t *terminal) unsubscribe(ch chan []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.subs[ch]; ok {
		delete(t.subs, ch)
		close(ch)
	}
}

// input types b into the shell. Once the shell has ended, enter starts a
// new one and other keys are dropped.
func (t *terminal) input(b []byte) error {
	t.mu.Lock()
	if !t.running {
		defer t.mu.Unlock()
		for _, c := range b {
			if c == '\r' {
				t.ring = nil
				t.sendLocked([]byte("\x1bc")) // a fresh screen for the new shell
				return t.startLocked()
			}
		}
		return nil
	}
	m := t.pty
	t.mu.Unlock()
	_, err := m.Write(b)
	if bytes.ContainsRune(b, '\r') {
		t.renameSoon()
	}
	return err
}

// renameSoon reads the tab's name again once a command typed at the
// prompt has had time to start (one that prints nothing would never
// rename it otherwise), and again later for a slow shell.
func (t *terminal) renameSoon() {
	for _, d := range []time.Duration{150 * time.Millisecond, time.Second} {
		time.AfterFunc(d, func() { t.noteName(t.command()) })
	}
}

// run types line into the shell, then enter, starting a shell when none
// runs. It refuses while a command runs there, which would get the line.
func (t *terminal) run(line string) error {
	if c := t.command(); c != "" {
		return errTermBusy(c)
	}
	if err := t.start(); err != nil {
		return err
	}
	return t.enter(line)
}

func errTermBusy(command string) error {
	return fmt.Errorf("the terminal is running %s: quit it first", command)
}

// start starts a shell when none runs.
func (t *terminal) start() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.running && t.started {
		t.ring = nil
		t.sendLocked([]byte("\x1bc")) // a fresh screen for the new shell
	}
	return t.startLocked()
}

// enter types line into the shell, then enter.
func (t *terminal) enter(line string) error {
	t.mu.Lock()
	m := t.pty
	t.mu.Unlock()
	if m == nil {
		return errors.New("the shell has ended")
	}
	_, err := m.Write([]byte(line + "\r"))
	t.renameSoon()
	return err
}

// resize sets the terminal's size, kept for the next shell too.
func (t *terminal) resize(rows, cols uint16) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rows, t.cols = rows, cols
	if !t.running {
		return nil
	}
	return setPTYSize(t.pty, rows, cols)
}

// close stops the shell and lets every page go, for good.
func (t *terminal) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	if t.running {
		stopShell(t.cmd)
	}
	for ch := range t.subs {
		delete(t.subs, ch)
		close(ch)
	}
}

// terminal is p's first shell, made the first time one is asked for.
func (p *projectState) terminal() *terminal {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.terms) == 0 {
		p.addTerminalLocked()
	}
	return p.terms[0]
}

// terminalByID is p's shell with id, nil for none; id 0 is its first,
// made the first time one is asked for.
func (p *projectState) terminalByID(id int) *terminal {
	if id == 0 {
		return p.terminal()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range p.terms {
		if t.id == id {
			return t
		}
	}
	return nil
}

// addTerminalLocked makes p a new shell, last among its tabs. Its shell
// starts when a page first shows it.
func (p *projectState) addTerminalLocked() *terminal {
	idle := p.runEnded
	p.termNext++
	t := newTerminal(p.deps.Root, p.termEnv, func() {
		// Back at the prompt, an install may have just finished.
		p.recompileOnceFound()
		p.recompileAfterFix()
		if idle != nil {
			idle()
		}
	})
	t.id = p.termNext
	t.named = func() { p.sendTerms() }
	t.ended = func() { go p.setupAfterCommand() }
	p.terms = append(p.terms, t)
	return t
}

// errNoTerm answers a request for a shell that was closed.
var errNoTerm = errors.New("that terminal was closed")

// termsView is the "terms" event and the answer of /api/term/list, /new
// and /close: the shells' ids, in their tabs' order, and each one's name.
type termsView struct {
	IDs []int `json:"ids"`
	// Names are the tabs' names, by IDs' order: the command running in
	// each, else its shell's name; "" for a shell not started or ended.
	Names []string `json:"names"`
	// ID is the shell /api/term/new made, 0 otherwise.
	ID int `json:"id,omitempty"`
}

// termsNow is p's shells as they are now, making the first when there is
// none.
func (p *projectState) termsNow() termsView {
	p.mu.Lock()
	if len(p.terms) == 0 {
		p.addTerminalLocked()
	}
	terms := append([]*terminal(nil), p.terms...)
	p.mu.Unlock()
	v := termsView{IDs: make([]int, len(terms)), Names: make([]string, len(terms))}
	for i, t := range terms {
		v.IDs[i], v.Names[i] = t.id, t.title()
	}
	return v
}

// sendTerms tells every page p's shells, as they are now.
func (p *projectState) sendTerms() termsView {
	v := p.termsNow()
	p.hub.send("terms", v)
	return v
}

// termCommand is the command running in one of p's shells, "" for none.
func (p *projectState) termCommand() string {
	p.mu.Lock()
	terms := append([]*terminal(nil), p.terms...)
	p.mu.Unlock()
	for _, t := range terms {
		if c := t.command(); c != "" {
			return c
		}
	}
	return ""
}

// termState is GET /api/term/state: the command running in a terminal,
// which closing the project would stop.
func (p *projectState) termState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, struct {
		Command string `json:"command"`
	}{p.termCommand()})
}

// termList is GET /api/term/list: the shells the terminal tab shows.
func (p *projectState) termList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, p.termsNow())
}

// termNew is POST /api/term/new: another shell, last among the tabs.
func (p *projectState) termNew(w http.ResponseWriter, r *http.Request) {
	if !termSupported {
		http.Error(w, "the terminal tab needs macOS or Linux", http.StatusNotFound)
		return
	}
	p.mu.Lock()
	if len(p.terms) == 0 {
		p.addTerminalLocked() // the first, which the tab showed
	}
	t := p.addTerminalLocked()
	p.mu.Unlock()
	v := p.sendTerms()
	v.ID = t.id
	writeJSON(w, v)
}

// termClose is POST /api/term/close: stop a shell and drop its tab. The
// last one closed leaves a new one, which starts when the tab shows.
func (p *projectState) termClose(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Term int `json:"term"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	p.mu.Lock()
	var gone *terminal
	for i, t := range p.terms {
		if t.id == req.Term {
			gone = t
			p.terms = append(p.terms[:i:i], p.terms[i+1:]...)
			break
		}
	}
	p.mu.Unlock()
	if gone != nil {
		gone.close()
	}
	writeJSON(w, p.sendTerms())
}

// termStream is GET /api/term/stream: the terminal's output, over a
// WebSocket. A WebSocket can't carry the project header, so the project
// comes in the query, as the event stream's does.
func (s *Server) termStream(w http.ResponseWriter, r *http.Request) {
	if !termSupported {
		http.Error(w, "the terminal tab needs macOS or Linux", http.StatusNotFound)
		return
	}
	var p *projectState
	if key := r.URL.Query().Get("project"); key == gcpSetupKey {
		if p = s.gcpHost(r, key); p == nil {
			http.Error(w, errNotOpen.Error(), http.StatusForbidden)
			return
		}
	} else if key != "" {
		s.mu.Lock()
		if op := s.openByKeyLocked(key); op != nil {
			p = op.p
		}
		s.mu.Unlock()
		if p == nil {
			http.Error(w, errNotOpen.Error(), http.StatusConflict)
			return
		}
	} else if p = s.project(w, r); p == nil {
		return
	}
	id, _ := strconv.Atoi(r.URL.Query().Get("term"))
	t := p.terminalByID(id)
	if t == nil {
		http.Error(w, errNoTerm.Error(), http.StatusNotFound)
		return
	}
	screen, ch, err := t.subscribe()
	if err != nil {
		writeError(w, err)
		return
	}
	defer t.unsubscribe(ch)
	ws := upgradeWS(w, r)
	if ws == nil {
		return
	}
	defer ws.close(1000)
	// The screen so far goes first, even empty: the page tells it from
	// new output by being first, and doesn't answer the queries in it.
	if ws.write(wsBinary, screen) != nil {
		return
	}
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-ws.done:
			return
		case <-tick.C:
			if ws.write(wsPing, nil) != nil {
				return
			}
		case b, ok := <-ch:
			if !ok || ws.write(wsBinary, b) != nil {
				return
			}
		}
	}
}

// termInput is POST /api/term/input: keys typed in one of the terminal
// tab's shells.
func (p *projectState) termInput(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Term int    `json:"term"`
		Data string `json:"data"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	t := p.terminalByID(req.Term)
	if t == nil {
		http.Error(w, errNoTerm.Error(), http.StatusNotFound)
		return
	}
	if err := t.input([]byte(req.Data)); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, okView{OK: true})
}

// cliMissing says the project opened without its CLI and it still can't
// be found.
func (p *projectState) cliMissing() bool {
	p.mu.Lock()
	in, found := p.install, p.cliFound
	p.mu.Unlock()
	return in != nil && !found && !in.Found()
}

// recompileOnceFound compiles the project again the first time the CLI it
// opened without can be found, while its compile still fails.
func (p *projectState) recompileOnceFound() {
	p.mu.Lock()
	in, waiting := p.install, p.install != nil && !p.cliFound && p.st.Err != nil
	p.mu.Unlock()
	if !waiting || !in.Found() {
		return
	}
	p.mu.Lock()
	again := !p.cliFound
	p.cliFound = true
	p.mu.Unlock()
	if again {
		p.deps.Engine.Recompile(in.Name + " is installed")
	}
}

// termResize is POST /api/term/resize: a shell's rows and columns.
func (p *projectState) termResize(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Term int    `json:"term"`
		Rows uint16 `json:"rows"`
		Cols uint16 `json:"cols"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	t := p.terminalByID(req.Term)
	if t == nil {
		http.Error(w, errNoTerm.Error(), http.StatusNotFound)
		return
	}
	if err := t.resize(req.Rows, req.Cols); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, okView{OK: true})
}
