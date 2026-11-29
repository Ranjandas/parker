package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeShell echoes what it's typed as "> line", and ends with code 3 on
// "exit".
type fakeShell struct {
	lab, node  string
	cols, rows int
	out        *io.PipeReader
	w          *io.PipeWriter
	mu         sync.Mutex
	closed     bool
	code       int
}

func (f *fakeShell) Read(p []byte) (int, error) { return f.out.Read(p) }
func (f *fakeShell) Write(p []byte) (int, error) {
	s := string(p)
	go func() {
		if strings.TrimSpace(s) == "exit" {
			f.mu.Lock()
			f.code = 3
			f.mu.Unlock()
			_ = f.w.Close()
			return
		}
		_, _ = f.w.Write([]byte("> " + s))
	}()
	return len(p), nil
}
func (f *fakeShell) Resize(cols, rows int) error {
	f.mu.Lock()
	f.cols, f.rows = cols, rows
	f.mu.Unlock()
	return nil
}
func (f *fakeShell) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return f.w.Close()
}
func (f *fakeShell) ExitCode() int  { f.mu.Lock(); defer f.mu.Unlock(); return f.code }
func (f *fakeShell) isClosed() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.closed }

type fakeShells struct {
	mu     sync.Mutex
	opened []*fakeShell
}

func (fs *fakeShells) open(_ context.Context, lab, node string, cols, rows int) (Shell, error) {
	if node == "nope" {
		return nil, errors.New(`no node "nope" in lab`)
	}
	r, w := io.Pipe()
	f := &fakeShell{lab: lab, node: node, cols: cols, rows: rows, out: r, w: w}
	go func() { _, _ = w.Write([]byte(node + " # ")) }()
	fs.mu.Lock()
	fs.opened = append(fs.opened, f)
	fs.mu.Unlock()
	return f, nil
}

func (fs *fakeShells) last() *fakeShell {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.opened[len(fs.opened)-1]
}

func termServer(t *testing.T, shells ShellOpener) (*httptest.Server, *Handler, string) {
	t.Helper()
	h := New(Options{API: &fakeAPI{}, Token: "s3cret", Shells: shells})
	srv := httptest.NewServer(h)
	t.Cleanup(func() { h.Close(); srv.Close() })
	return srv, h, login(t, h)
}

func dialTerm(t *testing.T, srv *httptest.Server, cookie, query string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hdr := http.Header{"Origin": {srv.URL}}
	if cookie != "" {
		hdr.Set("Cookie", cookie)
	}
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ui/term?"+query, &websocket.DialOptions{HTTPHeader: hdr})
	if c != nil {
		t.Cleanup(func() { c.CloseNow() })
	}
	return c, resp, err
}

// next reads frames until one satisfies ok, returning the text it saw.
func next(t *testing.T, c *websocket.Conn, ok func(typ websocket.MessageType, b []byte) bool) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var seen strings.Builder
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v (saw %q)", err, seen.String())
		}
		seen.Write(b)
		if ok(typ, b) {
			return seen.String()
		}
	}
}

func msgOf(b []byte) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func isMsg(t string) func(websocket.MessageType, []byte) bool {
	return func(typ websocket.MessageType, b []byte) bool {
		return typ == websocket.MessageText && msgOf(b)["t"] == t
	}
}

func hasOutput(s string) func(websocket.MessageType, []byte) bool {
	var got strings.Builder
	return func(typ websocket.MessageType, b []byte) bool {
		if typ == websocket.MessageBinary {
			got.Write(b)
		}
		return strings.Contains(got.String(), s)
	}
}

func TestTerminalShell(t *testing.T) {
	fs := &fakeShells{}
	srv, _, cookie := termServer(t, fs.open)
	c, _, err := dialTerm(t, srv, cookie, "lab=meshfed&node=dc1-web&cols=120&rows=30")
	if err != nil {
		t.Fatal(err)
	}
	hello := msgOf([]byte(next(t, c, isMsg("hello"))))
	if hello["node"] != "dc1-web" || hello["lab"] != "meshfed" || hello["id"] == "" {
		t.Fatalf("hello: %v", hello)
	}
	next(t, c, hasOutput("dc1-web # "))
	f := fs.last()
	if f.lab != "meshfed" || f.cols != 120 || f.rows != 30 {
		t.Errorf("opened %+v", f)
	}
	ctx := context.Background()
	_ = c.Write(ctx, websocket.MessageBinary, []byte("consul members\n"))
	next(t, c, hasOutput("> consul members"))
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"t":"size","cols":90,"rows":20}`))
	_ = c.Write(ctx, websocket.MessageBinary, []byte("exit\n"))
	exit := msgOf([]byte(next(t, c, isMsg("exit"))))
	if exit["code"] != float64(3) {
		t.Errorf("exit: %v", exit)
	}
	f.mu.Lock()
	cols, rows := f.cols, f.rows
	f.mu.Unlock()
	if cols != 90 || rows != 20 {
		t.Errorf("resize: %dx%d", cols, rows)
	}
}

func TestTerminalReattach(t *testing.T) {
	fs := &fakeShells{}
	srv, h, cookie := termServer(t, fs.open)
	c, _, err := dialTerm(t, srv, cookie, "lab=meshfed&node=dc1-server-1")
	if err != nil {
		t.Fatal(err)
	}
	id := msgOf([]byte(next(t, c, isMsg("hello"))))["id"].(string)
	_ = c.Write(context.Background(), websocket.MessageBinary, []byte("consul config list -kind service-resolver\n"))
	next(t, c, hasOutput("service-resolver"))
	c.CloseNow() // the page reloads

	// The list shows it, and a new page gets its output again.
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/ui/terms", nil)
	r.Header.Set("Cookie", cookie)
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), id) || !strings.Contains(w.Body.String(), `"node":"dc1-server-1"`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	c2, _, err := dialTerm(t, srv, cookie, "id="+id)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgOf([]byte(next(t, c2, isMsg("hello")))); got["id"] != id {
		t.Fatalf("reattached to %v", got)
	}
	next(t, c2, hasOutput("> consul config list -kind service-resolver"))
	if fs.last().isClosed() || len(fs.opened) != 1 {
		t.Error("reattaching started another shell or ended this one")
	}

	// Closing the tab ends it.
	w = httptest.NewRecorder()
	r = httptest.NewRequest("DELETE", "/ui/terms/"+id, nil)
	r.Header.Set("Cookie", cookie)
	r.Header.Set("Origin", "https://evil.example")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-origin DELETE: %d", w.Code)
	}
	r.Header.Del("Origin")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent || !fs.last().isClosed() {
		t.Errorf("DELETE: %d, closed %v", w.Code, fs.last().isClosed())
	}
	if c3, _, err := dialTerm(t, srv, cookie, "id="+id); err == nil {
		if m := msgOf([]byte(next(t, c3, isMsg("error")))); !strings.Contains(m["message"].(string), "ended") {
			t.Errorf("reattach after DELETE: %v", m)
		}
	}
}

func TestTerminalShellEndsWithNoPage(t *testing.T) {
	old := TermKeep
	TermKeep = 50 * time.Millisecond
	t.Cleanup(func() { TermKeep = old })
	fs := &fakeShells{}
	srv, _, cookie := termServer(t, fs.open)
	c, _, err := dialTerm(t, srv, cookie, "lab=meshfed&node=dc1-web")
	if err != nil {
		t.Fatal(err)
	}
	next(t, c, isMsg("hello"))
	c.CloseNow()
	deadline := time.Now().Add(3 * time.Second)
	for !fs.last().isClosed() {
		if time.Now().After(deadline) {
			t.Fatal("the shell is still open with no page attached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTerminalLimitsAndErrors(t *testing.T) {
	old := TermMax
	TermMax = 2
	t.Cleanup(func() { TermMax = old })
	fs := &fakeShells{}
	srv, _, cookie := termServer(t, fs.open)

	c, _, err := dialTerm(t, srv, cookie, "lab=meshfed&node=nope")
	if err != nil {
		t.Fatal(err)
	}
	if m := msgOf([]byte(next(t, c, isMsg("error")))); !strings.Contains(m["message"].(string), `no node "nope"`) {
		t.Errorf("bad node: %v", m)
	}
	for i := 0; i < 2; i++ {
		c, _, err := dialTerm(t, srv, cookie, "lab=meshfed&node=dc1-web")
		if err != nil {
			t.Fatal(err)
		}
		next(t, c, isMsg("hello"))
	}
	c, _, err = dialTerm(t, srv, cookie, "lab=meshfed&node=dc1-web")
	if err != nil {
		t.Fatal(err)
	}
	if m := msgOf([]byte(next(t, c, isMsg("error")))); !strings.Contains(m["message"].(string), "2 shells are open") {
		t.Errorf("over the cap: %v", m)
	}
}

func TestTerminalNeedsSignInAndSameOrigin(t *testing.T) {
	srv, _, cookie := termServer(t, (&fakeShells{}).open)
	if _, resp, err := dialTerm(t, srv, "", "lab=meshfed&node=dc1-web"); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no session: %v %v", err, resp)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ui/term?lab=meshfed&node=dc1-web",
		&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie}, "Origin": {"https://evil.example"}}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin: %v %v", err, resp)
	}
}

func TestTerminalOff(t *testing.T) {
	srv, h, cookie := termServer(t, nil)
	_, resp, err := dialTerm(t, srv, cookie, "lab=meshfed&node=dc1-web")
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("off: %v %v", err, resp)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/ui/terms", nil)
	r.Header.Set("Cookie", cookie)
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "--terminal") {
		t.Errorf("list when off: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/ui/info", nil)
	r.Header.Set("Cookie", cookie)
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"terminal":false`) {
		t.Errorf("info: %s", w.Body)
	}
}
