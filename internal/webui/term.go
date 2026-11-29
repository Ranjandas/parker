package webui

// The terminal: shells in lab nodes, streamed to the page over a websocket.
//
//	GET    /ui/term?lab=L&node=N&cols=C&rows=R   websocket: a new shell
//	GET    /ui/term?id=ID                        websocket: reattach to one
//	GET    /ui/terms                             the open shells (JSON)
//	DELETE /ui/terms/ID                          end one
//
// On the websocket, binary frames are the shell's bytes both ways. Text
// frames are JSON: the page sends {"t":"size","cols":C,"rows":R}; the
// server sends {"t":"hello",...} first, then {"t":"exit","code":N} when the
// shell ends, or {"t":"error","message":...} when it can't start.
//
// A shell outlives the page: with no page attached it lives on for
// TermKeep, so a reload reattaches and replays its recent output. Closing
// its tab (DELETE) ends it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Shell is a shell running in a node, with a terminal.
type Shell interface {
	// Read returns the shell's output, and io.EOF once it has ended.
	Read(p []byte) (int, error)
	// Write types into it.
	Write(p []byte) (int, error)
	Resize(cols, rows int) error
	// Close ends it.
	Close() error
	// ExitCode is how it ended, once Read has returned io.EOF; -1 when
	// unknown.
	ExitCode() int
}

// ShellOpener starts a shell in a node of a running lab.
type ShellOpener func(ctx context.Context, lab, node string, cols, rows int) (Shell, error)

var (
	// TermKeep is how long a shell lives on with no page attached.
	TermKeep = 5 * time.Minute
	// TermMax caps the shells one UI keeps open.
	TermMax = 16
	// termScrollback is how much recent output a reattaching page gets.
	termScrollback = 1 << 20
)

const termPath, termsPath = "/ui/term", "/ui/terms"

// TermOff is what the UI says when it runs without a terminal.
const TermOff = "the terminal is off on this UI; start the daemon with --terminal to allow it"

type termHub struct {
	mu     sync.Mutex
	shells map[string]*termShell
}

type termShell struct {
	id, lab, node string
	started       time.Time
	sh            Shell

	mu       sync.Mutex
	buf      []byte          // the last termScrollback bytes of output
	conn     *websocket.Conn // the attached page, if any
	ended    bool
	code     int
	detached time.Time   // when the last page left; zero while attached
	expire   *time.Timer // ends the shell TermKeep after the page left
}

// termInfo is a shell as /ui/terms lists it.
type termInfo struct {
	ID       string    `json:"id"`
	Lab      string    `json:"lab"`
	Node     string    `json:"node"`
	Started  time.Time `json:"started"`
	Attached bool      `json:"attached"`
	Ended    bool      `json:"ended"`
	ExitCode *int      `json:"exitCode,omitempty"`
}

// terms serves /ui/term and /ui/terms.
func (h *Handler) terms(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if !h.valid(r) {
		jsonError(w, http.StatusUnauthorized, "sign in again")
		return
	}
	if h.o.Shells == nil {
		jsonError(w, http.StatusForbidden, TermOff)
		return
	}
	switch {
	case r.URL.Path == termPath && r.Method == http.MethodGet:
		h.termSocket(w, r)
	case r.URL.Path == termsPath && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"shells": h.hub.list()})
	case strings.HasPrefix(r.URL.Path, termsPath+"/") && r.Method == http.MethodDelete:
		if !h.hub.end(strings.TrimPrefix(r.URL.Path, termsPath+"/")) {
			jsonError(w, http.StatusNotFound, "no such shell")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

func (h *Handler) termSocket(w http.ResponseWriter, r *http.Request) {
	// sameOrigin has checked Origin; the library checks it again.
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx := r.Context()
	q := r.URL.Query()

	var ts *termShell
	if id := q.Get("id"); id != "" {
		if ts = h.hub.get(id); ts == nil {
			termFail(ctx, c, "that shell has ended")
			return
		}
	} else {
		cols, _ := strconv.Atoi(q.Get("cols"))
		rows, _ := strconv.Atoi(q.Get("rows"))
		if ts, err = h.hub.open(h.o.Shells, q.Get("lab"), q.Get("node"), cols, rows); err != nil {
			termFail(ctx, c, err.Error())
			return
		}
	}
	if !ts.attach(ctx, c) {
		return
	}
	defer ts.detach(c, &h.hub)
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageBinary {
			_, _ = ts.sh.Write(b)
			continue
		}
		var m struct {
			T          string
			Cols, Rows int
		}
		if json.Unmarshal(b, &m) == nil && m.T == "size" && m.Cols > 0 && m.Rows > 0 {
			_ = ts.sh.Resize(m.Cols, m.Rows)
		}
	}
}

func termFail(ctx context.Context, c *websocket.Conn, msg string) {
	_ = termSend(ctx, c, map[string]any{"t": "error", "message": msg})
	_ = c.Close(websocket.StatusPolicyViolation, "")
}

func termSend(ctx context.Context, c *websocket.Conn, v any) error {
	b, _ := json.Marshal(v)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.Write(ctx, websocket.MessageText, b)
}

func (hub *termHub) open(open ShellOpener, lab, node string, cols, rows int) (*termShell, error) {
	if lab == "" || node == "" {
		return nil, errors.New("want lab and node")
	}
	if cols <= 0 || rows <= 0 || cols > 1000 || rows > 1000 {
		cols, rows = 80, 24
	}
	hub.mu.Lock()
	live := 0
	for _, ts := range hub.shells {
		if !ts.isEnded() {
			live++
		}
	}
	hub.mu.Unlock()
	if live >= TermMax {
		return nil, fmt.Errorf("%d shells are open, the most this UI keeps; close one first", TermMax)
	}
	// The shell outlives this request; Close ends it.
	sh, err := open(context.Background(), lab, node, cols, rows)
	if err != nil {
		return nil, err
	}
	ts := &termShell{id: newID()[:24], lab: lab, node: node, started: time.Now(), sh: sh, code: -1}
	hub.mu.Lock()
	if hub.shells == nil {
		hub.shells = map[string]*termShell{}
	}
	hub.shells[ts.id] = ts
	hub.mu.Unlock()
	go ts.pump()
	return ts, nil
}

func (hub *termHub) get(id string) *termShell {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.shells[id]
}

func (hub *termHub) end(id string) bool {
	hub.mu.Lock()
	ts := hub.shells[id]
	delete(hub.shells, id)
	hub.mu.Unlock()
	if ts == nil {
		return false
	}
	ts.mu.Lock()
	if ts.expire != nil {
		ts.expire.Stop()
	}
	c := ts.conn
	ts.conn = nil
	ts.mu.Unlock()
	_ = ts.sh.Close()
	if c != nil {
		go c.Close(websocket.StatusNormalClosure, "closed") // waits for the page's reply
	}
	return true
}

// close ends every shell (the UI is stopping).
func (hub *termHub) close() {
	hub.mu.Lock()
	ids := make([]string, 0, len(hub.shells))
	for id := range hub.shells {
		ids = append(ids, id)
	}
	hub.mu.Unlock()
	for _, id := range ids {
		hub.end(id)
	}
}

func (hub *termHub) list() []termInfo {
	hub.mu.Lock()
	out := make([]termInfo, 0, len(hub.shells))
	for _, ts := range hub.shells {
		out = append(out, ts.info())
	}
	hub.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Started.Before(out[j].Started) })
	return out
}

func (ts *termShell) info() termInfo {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	i := termInfo{ID: ts.id, Lab: ts.lab, Node: ts.node, Started: ts.started, Attached: ts.conn != nil, Ended: ts.ended}
	if ts.ended {
		code := ts.code
		i.ExitCode = &code
	}
	return i
}

func (ts *termShell) isEnded() bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.ended
}

// pump copies the shell's output to the scrollback and the attached page.
func (ts *termShell) pump() {
	buf := make([]byte, 32<<10)
	for {
		n, err := ts.sh.Read(buf)
		if n > 0 {
			ts.output(buf[:n])
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				ts.output([]byte("\r\n[parker: " + err.Error() + "]\r\n"))
			}
			break
		}
	}
	ts.mu.Lock()
	ts.ended, ts.code = true, ts.sh.ExitCode()
	c, code := ts.conn, ts.code
	ts.mu.Unlock()
	if c != nil {
		_ = termSend(context.Background(), c, map[string]any{"t": "exit", "code": code})
	}
}

func (ts *termShell) output(b []byte) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.buf = append(ts.buf, b...)
	if over := len(ts.buf) - termScrollback; over > 0 {
		ts.buf = append(ts.buf[:0:0], ts.buf[over:]...)
	}
	if ts.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := ts.conn.Write(ctx, websocket.MessageBinary, b)
		cancel()
		if err != nil {
			_ = ts.conn.CloseNow()
		}
	}
}

// attach makes c the shell's page: a page already attached is let go, and
// c gets the hello and the scrollback.
func (ts *termShell) attach(ctx context.Context, c *websocket.Conn) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if old := ts.conn; old != nil {
		go old.Close(websocket.StatusNormalClosure, "opened in another page")
	}
	if ts.expire != nil {
		ts.expire.Stop()
		ts.expire = nil
	}
	ts.conn, ts.detached = c, time.Time{}
	hello := map[string]any{"t": "hello", "id": ts.id, "lab": ts.lab, "node": ts.node, "ended": ts.ended}
	if termSend(ctx, c, hello) != nil {
		ts.conn = nil
		return false
	}
	if len(ts.buf) > 0 {
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := c.Write(wctx, websocket.MessageBinary, ts.buf)
		cancel()
		if err != nil {
			ts.conn = nil
			return false
		}
	}
	if ts.ended {
		_ = termSend(ctx, c, map[string]any{"t": "exit", "code": ts.code})
	}
	return true
}

// detach lets c go; with no page left, the shell ends after TermKeep.
func (ts *termShell) detach(c *websocket.Conn, hub *termHub) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.conn != c {
		return // another page took it over, or it was closed
	}
	ts.conn, ts.detached = nil, time.Now()
	ts.expire = time.AfterFunc(TermKeep, func() { hub.end(ts.id) })
}
