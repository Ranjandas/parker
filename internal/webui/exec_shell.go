package webui

import (
	"context"
	"errors"
	"io"
	"sync"

	"connectrpc.com/connect"

	parkerv1 "github.com/Ranjandas/parker/internal/api/parkerv1"
	"github.com/Ranjandas/parker/internal/api/parkerv1/parkerv1connect"
)

// ExecShells opens the terminal's shells with the API's Exec call: the
// same shell as `parker exec LAB NODE` (the node's network, history and
// prompt, and the consul CLI's environment).
func ExecShells(c parkerv1connect.ParkerServiceClient) ShellOpener {
	return func(ctx context.Context, lab, node string, cols, rows int) (Shell, error) {
		ctx, cancel := context.WithCancel(ctx)
		st := c.Exec(ctx)
		start := &parkerv1.ExecStart{Lab: lab, Node: node, Tty: true,
			Size: &parkerv1.TermSize{Cols: uint32(cols), Rows: uint32(rows)},
			Env:  []string{"TERM=xterm-256color", "COLORTERM=truecolor"}}
		if err := st.Send(&parkerv1.ExecRequest{Msg: &parkerv1.ExecRequest_Start{Start: start}}); err != nil {
			cancel()
			return nil, execErr(err)
		}
		return &execShell{st: st, cancel: cancel, code: -1}, nil
	}
}

type execShell struct {
	st     *connect.BidiStreamForClient[parkerv1.ExecRequest, parkerv1.ExecResponse]
	cancel context.CancelFunc
	send   sync.Mutex
	rest   []byte // output Read hasn't returned yet
	code   int
}

func (e *execShell) Read(p []byte) (int, error) {
	for len(e.rest) == 0 {
		m, err := e.st.Receive()
		if err != nil {
			e.cancel()
			if errors.Is(err, io.EOF) {
				return 0, io.EOF
			}
			return 0, execErr(err)
		}
		switch m := m.Msg.(type) {
		case *parkerv1.ExecResponse_Stdout:
			e.rest = m.Stdout
		case *parkerv1.ExecResponse_Stderr:
			e.rest = m.Stderr
		case *parkerv1.ExecResponse_ExitCode:
			e.code = int(m.ExitCode)
			e.cancel()
			return 0, io.EOF
		}
	}
	n := copy(p, e.rest)
	e.rest = e.rest[n:]
	return n, nil
}

func (e *execShell) Write(p []byte) (int, error) {
	e.send.Lock()
	defer e.send.Unlock()
	if err := e.st.Send(&parkerv1.ExecRequest{Msg: &parkerv1.ExecRequest_Stdin{Stdin: append([]byte(nil), p...)}}); err != nil {
		return 0, execErr(err)
	}
	return len(p), nil
}

func (e *execShell) Resize(cols, rows int) error {
	e.send.Lock()
	defer e.send.Unlock()
	return e.st.Send(&parkerv1.ExecRequest{Msg: &parkerv1.ExecRequest_Resize{Resize: &parkerv1.TermSize{Cols: uint32(cols), Rows: uint32(rows)}}})
}

// Close ends the stream, and with it the shell on the daemon.
func (e *execShell) Close() error { e.cancel(); return nil }

func (e *execShell) ExitCode() int { return e.code }

// execErr is the daemon's message without Connect's code prefix.
func execErr(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return errors.New(ce.Message())
	}
	return err
}
