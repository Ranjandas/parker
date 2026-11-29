//go:build linux

package supervisor

import (
	"bytes"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A node's init and a process joined to it, in this process's own network
// namespace. Needs root or a user namespace (CI: unshare -Urnm):
//
//	PARKER_LIVE_NODES=1 unshare -Urnm go test -run NodeNamespacesLive ./internal/supervisor
func TestNodeNamespacesLive(t *testing.T) {
	if os.Getenv("PARKER_LIVE_NODES") == "" {
		t.Skip("set PARKER_LIVE_NODES=1 (needs root or unshare -Urnm)")
	}
	dir := t.TempDir()
	const net = "/proc/self/ns/net"
	pid, err := startInit(net, "node-x", dir)
	if err != nil {
		b, _ := os.ReadFile(dir + "/init.log")
		t.Fatalf("start init: %v\n%s", err, b)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	if !isInit(pid) {
		t.Fatalf("pid %d isn't PID 1 of its namespace", pid)
	}

	var out bytes.Buffer
	cmd := exec.Command("sh", "-c", `echo $$; hostname; ls /proc | grep -c '^[0-9]*$'`)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := inNodeNS(net, pid, cmd.Start); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	got := strings.Fields(out.String())
	// PID 2 in the node (init is 1), the node's hostname, and only init
	// and the shell in its /proc (ls and grep are 2 more).
	if len(got) != 3 || got[0] == strconv.Itoa(cmd.Process.Pid) || got[1] != "node-x" {
		t.Fatalf("in the node: %q (host pid %d)", got, cmd.Process.Pid)
	}
	if n, _ := strconv.Atoi(got[2]); n > 4 {
		t.Errorf("the node's /proc lists %d processes, want only its own", n)
	}
	if h, _ := os.Hostname(); h == "node-x" {
		t.Error("the node's hostname leaked to the host")
	}

	// SIGTERM: the init leaves once nothing else runs in the node.
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(3 * time.Second)
	for isInit(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if isInit(pid) {
		t.Error("init still running 3s after SIGTERM with the node empty")
	}
}

func TestIsInitSelf(t *testing.T) {
	// This test process isn't PID 1 of anything.
	if isInit(os.Getpid()) {
		t.Error("isInit(self) = true")
	}
	if isInit(1 << 30) {
		t.Error("isInit(no such pid) = true")
	}
}
