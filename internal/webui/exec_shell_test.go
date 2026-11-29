package webui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"

	parkerv1 "github.com/Ranjandas/parker/internal/api/parkerv1"
	"github.com/Ranjandas/parker/internal/api/parkerv1/parkerv1connect"
)

type execAPI struct {
	parkerv1connect.UnimplementedParkerServiceHandler
	start chan *parkerv1.ExecStart
}

func (a *execAPI) Exec(_ context.Context, st *connect.BidiStream[parkerv1.ExecRequest, parkerv1.ExecResponse]) error {
	m, err := st.Receive()
	if err != nil {
		return err
	}
	start := m.GetStart()
	a.start <- start
	if start.Lab != "meshfed" {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("lab %q: not running", start.Lab))
	}
	if err := st.Send(&parkerv1.ExecResponse{Msg: &parkerv1.ExecResponse_Stdout{Stdout: []byte(start.Node + " # ")}}); err != nil {
		return err
	}
	for {
		m, err := st.Receive()
		if err != nil {
			return nil
		}
		if r := m.GetResize(); r != nil {
			_ = st.Send(&parkerv1.ExecResponse{Msg: &parkerv1.ExecResponse_Stdout{Stdout: []byte(fmt.Sprintf("[%dx%d]", r.Cols, r.Rows))}})
		}
		if in := m.GetStdin(); in != nil {
			if string(in) == "exit\r" {
				return st.Send(&parkerv1.ExecResponse{Msg: &parkerv1.ExecResponse_ExitCode{ExitCode: 7}})
			}
			_ = st.Send(&parkerv1.ExecResponse{Msg: &parkerv1.ExecResponse_Stderr{Stderr: in}})
		}
	}
}

func TestExecShells(t *testing.T) {
	api := &execAPI{start: make(chan *parkerv1.ExecStart, 2)}
	mux := http.NewServeMux()
	mux.Handle(parkerv1connect.NewParkerServiceHandler(api))
	srv := httptest.NewUnstartedServer(mux)
	srv.EnableHTTP2 = true // Exec streams both ways
	srv.StartTLS()
	defer srv.Close()
	open := ExecShells(parkerv1connect.NewParkerServiceClient(srv.Client(), srv.URL, connect.WithGRPC()))

	sh, err := open(context.Background(), "meshfed", "dc1/web", 132, 40)
	if err != nil {
		t.Fatal(err)
	}
	st := <-api.start
	if !st.Tty || st.Size.GetCols() != 132 || st.Size.GetRows() != 40 || st.Node != "dc1/web" || !strings.Contains(strings.Join(st.Env, " "), "TERM=xterm-256color") {
		t.Errorf("start: %v", st)
	}
	_ = sh.Resize(100, 30)
	_, _ = sh.Write([]byte("ls\r"))
	_, _ = sh.Write([]byte("exit\r"))
	out, err := io.ReadAll(sh)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "dc1/web # [100x30]ls\r" || sh.ExitCode() != 7 {
		t.Errorf("output %q, exit %d", out, sh.ExitCode())
	}

	// A lab that isn't running: the daemon's message, without Connect's code.
	sh, err = open(context.Background(), "gone", "dc1/web", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	<-api.start
	_, err = io.ReadAll(sh)
	if err == nil || err.Error() != `lab "gone": not running` || errors.Is(err, io.EOF) {
		t.Errorf("err %v", err)
	}
	if sh.ExitCode() != -1 {
		t.Errorf("exit %d", sh.ExitCode())
	}
}
