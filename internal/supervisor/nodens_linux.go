package supervisor

// A node is more than a network namespace: it has its own PID, mount and
// UTS namespaces too, so `ps` in a node shows that node's processes, a
// `pkill` there can't reach another node, `hostname` is the node's name,
// and nothing a node starts outlives it.
//
// Each node has a tiny init as PID 1 (this binary, re-executed with
// PARKER_NODE_INIT set; see init below). It mounts the node's own /proc
// and /sys, sets the hostname, reaps orphans and, on SIGTERM, leaves once
// the node's other processes have gone. Lab processes are never PID 1,
// which would ignore SIGTERM without a handler.
//
// Everything that starts a process in a node (the supervisor, exec in
// the daemon and the CLI, scenario run steps) goes through InNode, which
// forks the process inside all four namespaces. When a node has no init
// (a lab from before, or a host where the namespaces can't be made) it
// falls back to the network namespace alone, as before.
//
// This is not a sandbox: a node shares the host's filesystem and runs as
// root on it.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Ranjandas/parker/internal/netsetup"
)

// initEnv carries the node's hostname to the re-executed init.
const initEnv = "PARKER_NODE_INIT"

func init() {
	if host, ok := os.LookupEnv(initEnv); ok {
		os.Exit(nodeInit(host))
	}
}

// nodeInit is PID 1 of a node. fd 3, when open, is closed once the node's
// mounts and hostname are in place.
func nodeInit(host string) int {
	runtime.GOMAXPROCS(1)
	logf := func(format string, a ...any) { fmt.Fprintf(os.Stderr, "parker node init: "+format+"\n", a...) }
	// Mounts made here must not show up on the host.
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_SLAVE, ""); err != nil {
		logf("make mounts private: %v", err)
	} else {
		if err := unix.Mount("proc", "/proc", "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
			logf("mount /proc: %v (ps in this node shows the host's processes)", err)
		}
		// /sys/class/net then lists the node's interfaces.
		if err := unix.Mount("sysfs", "/sys", "sysfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
			logf("mount /sys: %v", err)
		}
	}
	if host != "" {
		if err := unix.Sethostname([]byte(host)); err != nil {
			logf("set hostname: %v", err)
		}
	}
	if f := os.NewFile(3, "ready"); f != nil {
		f.Close()
	}

	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGCHLD)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	stopping := false
	for {
		select {
		case s := <-sigs:
			if s != syscall.SIGCHLD {
				stopping = true
			}
		case <-tick.C:
		}
		// Orphans in the node come to PID 1: reap them.
		for {
			var ws unix.WaitStatus
			pid, err := unix.Wait4(-1, &ws, unix.WNOHANG, nil)
			if pid <= 0 || err != nil {
				break
			}
		}
		// Leaving ends every process left in the node, so wait for them
		// to finish their own shutdown first. A SIGKILL ends it anyway.
		if stopping && alone() {
			return 0
		}
	}
}

// alone reports whether PID 1 is the only process in its PID namespace.
func alone() bool {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil && pid != 1 {
			return false
		}
	}
	return true
}

// startInit starts a node's init inside its network namespace (nsPath), in new
// PID, mount and UTS namespaces, and waits until it has mounted /proc.
// The init lives until the lab goes down (netsetup.Down signals it).
func startInit(nsPath, node, dir string) (int, error) {
	self, err := os.Executable()
	if err != nil {
		return 0, err
	}
	lf, err := os.OpenFile(filepath.Join(dir, "init.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer lf.Close()
	r, w, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	cmd := exec.Command(self)
	cmd.Args[0] = "parker-node-init " + node
	cmd.Env = []string{initEnv + "=" + node, "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.Dir = "/"
	cmd.Stdout, cmd.Stderr = lf, lf
	cmd.ExtraFiles = []*os.File{w}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:     true,
		Cloneflags: syscall.CLONE_NEWPID | syscall.CLONE_NEWNS | syscall.CLONE_NEWUTS,
	}
	err = inNetns(nsPath, cmd.Start)
	w.Close()
	if err != nil {
		return 0, err
	}
	go func() { _ = cmd.Wait() }() // reap it when the lab goes down
	// The pipe closes when the init is ready, or exits.
	done := make(chan struct{})
	go func() { _, _ = r.Read(make([]byte, 1)); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		return 0, errors.New("node init did not start")
	}
	if !isInit(cmd.Process.Pid) {
		return 0, fmt.Errorf("node init exited (see %s)", filepath.Join(dir, "init.log"))
	}
	return cmd.Process.Pid, nil
}

// isInit reports whether pid is PID 1 of its own PID namespace.
func isInit(pid int) bool {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return false
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if f, ok := strings.CutPrefix(sc.Text(), "NSpid:"); ok {
			ids := strings.Fields(f)
			return len(ids) > 1 && ids[len(ids)-1] == "1"
		}
		if strings.HasPrefix(sc.Text(), "State:") && strings.Contains(sc.Text(), "zombie") {
			return false
		}
	}
	return false
}

// NodeInit finds the init of the node whose network namespace is at
// nsPath: the process in that namespace that is PID 1 of its own. 0 when
// the node has none.
func NodeInit(nsPath string) int {
	var st syscall.Stat_t
	if syscall.Stat(nsPath, &st) != nil {
		return 0
	}
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		var ps syscall.Stat_t
		if syscall.Stat(filepath.Join("/proc", e.Name(), "ns/net"), &ps) != nil || ps.Ino != st.Ino || ps.Dev != st.Dev {
			continue
		}
		if isInit(pid) {
			return pid
		}
	}
	return 0
}

// InNode runs fn so that a process it forks (cmd.Start, pty.Start) starts
// inside the node: its network namespace, and the PID, mount and UTS
// namespaces of its init when it has one.
func InNode(labName, node string, fn func() error) error {
	nsPath := netsetup.NetnsPath(labName, node)
	pid := NodeInit(nsPath)
	if pid == 0 {
		return inNetns(nsPath, fn)
	}
	return inNodeNS(nsPath, pid, fn)
}

// inNodeNS joins the namespaces on a thread of its own. Joining a mount
// namespace needs the thread's filesystem info unshared, so the thread
// can't go back to running other goroutines: it stays locked and ends
// with the goroutine.
func inNodeNS(nsPath string, pid int, fn func() error) error {
	errc := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: see above
		errc <- func() error {
			var fds []int
			defer func() {
				for _, fd := range fds {
					unix.Close(fd)
				}
			}()
			open := func(p string) (int, error) {
				fd, err := unix.Open(p, unix.O_RDONLY|unix.O_CLOEXEC, 0)
				if err == nil {
					fds = append(fds, fd)
				}
				return fd, err
			}
			netFd, err := open(nsPath)
			if err != nil {
				return fmt.Errorf("open netns %s: %w", nsPath, err)
			}
			// Open them all before joining any: the mount namespace
			// changes what /proc means.
			type ns struct {
				fd   int
				kind int
			}
			join := []ns{{netFd, unix.CLONE_NEWNET}}
			for _, k := range []struct {
				name string
				kind int
			}{{"uts", unix.CLONE_NEWUTS}, {"pid", unix.CLONE_NEWPID}, {"mnt", unix.CLONE_NEWNS}} {
				fd, err := open(filepath.Join("/proc", strconv.Itoa(pid), "ns", k.name))
				if err != nil {
					return fmt.Errorf("node init %d: %w", pid, err)
				}
				join = append(join, ns{fd, k.kind})
			}
			// The pid could have been reused since NodeInit: check it is
			// still in the node's network namespace.
			var a, b unix.Stat_t
			if unix.Fstat(netFd, &a) != nil || unix.Stat(filepath.Join("/proc", strconv.Itoa(pid), "ns/net"), &b) != nil || a.Ino != b.Ino {
				return errors.New("the node's init went away; is the lab going down?")
			}
			if err := unix.Unshare(unix.CLONE_FS); err != nil {
				return fmt.Errorf("unshare fs: %w", err)
			}
			for _, j := range join {
				if err := unix.Setns(j.fd, j.kind); err != nil {
					return fmt.Errorf("join the node's namespaces: %w", err)
				}
			}
			return fn()
		}()
	}()
	return <-errc
}
