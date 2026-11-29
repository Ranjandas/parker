package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	_ "embed"

	"github.com/creack/pty"

	"github.com/Ranjandas/parker/internal/webui"
)

// demoShells opens a local bash on a pty for each "node": no lab, no root,
// but a real terminal for working on the terminal panel. -terminal=false
// shows the panel as it is on a daemon UI without --terminal.
func demoShells(_ context.Context, lab, node string, cols, rows int) (webui.Shell, error) {
	bin := filepath.Join(os.TempDir(), "parker-uidemo-bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(bin, "consul"), consulStub, 0o755); err != nil {
		return nil, err
	}
	c := exec.Command("bash", "--norc", "--noprofile", "-i")
	c.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "PS1=\\[\\e[1;38;5;208m\\]"+node+" #\\[\\e[0m\\] ", "HISTFILE=/dev/null", "TERM=xterm-256color", "PARKER_LAB="+lab, "PARKER_NODE="+node)
	c.Dir = os.TempDir()
	f, err := pty.StartWithSize(c, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	return &demoShell{f: f, c: c, code: -1}, nil
}

// consulStub stands in for the consul CLI, so the demo terminal shows what
// a lab's shell would.
//
//go:embed consul.sh
var consulStub []byte

type demoShell struct {
	f    *os.File
	c    *exec.Cmd
	code int
}

func (s *demoShell) Read(p []byte) (int, error) {
	n, err := s.f.Read(p)
	if err != nil && n == 0 {
		// The pty reports EIO once bash has gone: that's the end.
		if s.c.ProcessState == nil {
			_ = s.c.Wait()
		}
		if s.c.ProcessState != nil {
			s.code = s.c.ProcessState.ExitCode()
		}
		return 0, io.EOF
	}
	return n, nil
}
func (s *demoShell) Write(p []byte) (int, error) { return s.f.Write(p) }
func (s *demoShell) Resize(cols, rows int) error {
	return pty.Setsize(s.f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}
func (s *demoShell) Close() error {
	if s.c.Process != nil {
		_ = s.c.Process.Kill()
	}
	return s.f.Close()
}
func (s *demoShell) ExitCode() int { return s.code }
