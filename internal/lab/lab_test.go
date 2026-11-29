package lab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/hashicorp/consul/api"

	"github.com/Ranjandas/parker/internal/spec"
)

func topo() *spec.File {
	return &spec.File{
		Parker:   spec.SchemaVersion,
		Name:     "demo",
		Versions: map[string]string{"consul": "1.22.7", "envoy": "1.30.0"},
		Networks: map[string]*spec.Network{"lan": {Subnet: "10.77.0.0/24"}, "b": {Subnet: "10.78.0.0/24"}},
		Nodes: map[string]*spec.RawNode{
			"dc1-server-1": {
				Networks:  map[string]*spec.Attachment{"lan": {IP: "10.77.0.10"}},
				Processes: map[string]*spec.Process{"consul": {Run: spec.Command{"consul", "agent"}}},
			},
			"box": {
				Networks: map[string]*spec.Attachment{"lan": {IP: "10.77.0.20"}, "b": {IP: "10.78.0.20"}},
				Processes: map[string]*spec.Process{
					"sleeper": {Run: spec.Command{"sleep", "300"}},
					"web":     {Run: spec.Command{"python3", "-m", "http.server"}},
				},
			},
		},
	}
}

func TestResolveNode(t *testing.T) {
	low := topo()
	for in, want := range map[string]string{"dc1/server-1": "dc1-server-1", "dc1-server-1": "dc1-server-1", "box": "box"} {
		got, err := ResolveNode(low, in)
		if err != nil || got != want {
			t.Errorf("ResolveNode(%q) = %q, %v", in, got, err)
		}
	}
	_, err := ResolveNode(low, "dc2/server-1")
	if err == nil || !strings.Contains(err.Error(), `no datacenter "dc2"`) {
		t.Errorf("unknown node: %v", err)
	}
}

func TestNodeIPsAndNeeds(t *testing.T) {
	low := topo()
	if got := NodeIPs(low.Nodes["box"]); !slices.Equal(got, []string{"10.78.0.20", "10.77.0.20"}) {
		t.Errorf("NodeIPs sorted by network name: %v", got)
	}
	if !Needs(low, "consul") || Needs(low, "envoy") {
		t.Error("Needs: consul is run, envoy is not")
	}
	for _, n := range low.Nodes {
		for _, p := range n.Processes {
			p.Uses = []string{"envoy"}
		}
	}
	if !Needs(low, "envoy") {
		t.Error("Needs: a process that uses envoy needs it")
	}
}

func TestLookPath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "tool")
	os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(dir, "data"), nil, 0o644)
	path := "/nonexistent:" + dir
	if got, err := LookPath("tool", path); err != nil || got != exe {
		t.Errorf("LookPath(tool) = %q, %v", got, err)
	}
	if _, err := LookPath("data", path); err == nil {
		t.Error("non-executable file found")
	}
	if got, _ := LookPath("./rel/x", path); got != "./rel/x" {
		t.Errorf("paths are returned as is: %q", got)
	}
}

func TestExecEnv(t *testing.T) {
	low := topo()
	low.Versions = nil // nothing to fetch
	t.Setenv("PATH", "/usr/bin")
	path, env := ExecEnv(low, "box", []string{"HOME=/root"}, nil)
	if path != "/usr/bin" {
		t.Errorf("path %q", path)
	}
	// PARKER_IP: the first network by name (NodeIPs order).
	want := []string{"HOME=/root", "PATH=/usr/bin", "PARKER_LAB=demo", "PARKER_NODE=box", "PARKER_IP=10.78.0.20"}
	if !slices.Equal(env, want) {
		t.Errorf("env %v, want %v", env, want)
	}
}

func TestExecEnvToken(t *testing.T) {
	low := topo()
	low.Versions = nil
	if ManagementToken(low) != "" {
		t.Fatal("token without ACLs")
	}
	for _, n := range low.Nodes {
		for _, p := range n.Processes {
			p.ReadyWhen = &spec.Ready{Consul: &spec.ConsulCheck{Leader: true, Token: "mgmt"}}
		}
	}
	_, env := ExecEnv(low, "box", nil, nil)
	if !slices.Contains(env, "CONSUL_HTTP_TOKEN=mgmt") {
		t.Errorf("env %v", env)
	}
}

func writeLab(t *testing.T, base string, low *spec.File) {
	t.Helper()
	dir := filepath.Join(base, low.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := yaml.Marshal(low)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, TopologyFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLabsAndStatusFromRunDir(t *testing.T) {
	base := t.TempDir()
	t.Setenv("PARKER_RUN_DIR", base)
	if labs, err := Labs(); err != nil || len(labs) != 0 {
		t.Fatalf("empty: %v %v", labs, err)
	}
	writeLab(t, base, topo())
	os.MkdirAll(filepath.Join(base, "not-a-lab"), 0o755) // no topology.yaml
	os.WriteFile(filepath.Join(base, "daemon.log"), nil, 0o644)
	labs, err := Labs()
	if err != nil || !slices.Equal(labs, []string{"demo"}) {
		t.Fatalf("Labs = %v, %v", labs, err)
	}

	// A state file with a pid that isn't in the (missing) namespace.
	state, _ := json.Marshal(map[string]any{"lab": "demo", "pids": map[string]int{"box/sleeper": os.Getpid()}})
	os.WriteFile(filepath.Join(base, "demo", "state.json"), state, 0o644)

	st, err := GetStatus("demo", nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Lab != "demo" || st.Supervised || st.RunDir != filepath.Join(base, "demo") {
		t.Errorf("status header: %+v", st)
	}
	if len(st.Nodes) != 2 || st.Nodes[0].Name != "box" || st.Nodes[1].Name != "dc1-server-1" {
		t.Fatalf("nodes: %+v", st.Nodes)
	}
	box := st.Nodes[0]
	if box.Namespace || len(box.Processes) != 2 || box.Processes[0].Name != "sleeper" {
		t.Fatalf("box: %+v", box)
	}
	sl := box.Processes[0]
	if sl.Pid != os.Getpid() || sl.Alive || sl.Ready != nil {
		t.Errorf("pid outside the lab's netns must not count as alive: %+v", sl)
	}
	if !strings.HasSuffix(sl.LogPath, "demo/nodes/box/sleeper.log") {
		t.Errorf("log path %q", sl.LogPath)
	}
	if st.Nodes[1].Role != "" {
		t.Errorf("no live agent, no role: %q", st.Nodes[1].Role)
	}

	if _, err := GetStatus("nope", nil); err == nil {
		t.Error("status of a missing lab")
	}
}

func TestRoleFrom(t *testing.T) {
	for _, c := range []struct {
		name   string
		server bool
		leader string
		ips    []string
		want   string
	}{
		{"client", false, "10.0.0.10:8300", []string{"10.0.0.100"}, "client"},
		{"leader", true, "10.0.0.10:8300", []string{"10.0.0.10"}, "leader"},
		{"follower", true, "10.0.0.10:8300", []string{"10.0.0.11"}, "follower"},
		{"no leader", true, "", []string{"10.0.0.11"}, "no-leader"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/agent/self":
					json.NewEncoder(w).Encode(map[string]any{"Config": map[string]any{"Server": c.server}})
				case "/v1/status/leader":
					json.NewEncoder(w).Encode(c.leader)
				}
			}))
			defer srv.Close()
			if got := roleFrom(srv.Client(), srv.URL, c.ips, ""); got != c.want {
				t.Errorf("role %q, want %q", got, c.want)
			}
		})
	}
	if got := roleFrom(http.DefaultClient, "http://127.0.0.1:1", nil, ""); got != "" {
		t.Errorf("unreachable agent: %q", got)
	}
}

func TestPrivHint(t *testing.T) {
	if PrivHint(nil) != nil {
		t.Error("nil stays nil")
	}
	err := PrivHint(errors.New("create bridge: operation not permitted"))
	if os.Geteuid() != 0 && !strings.Contains(err.Error(), "try sudo") {
		t.Errorf("no hint for non-root: %v", err)
	}
	if other := PrivHint(errors.New("boom")); other.Error() != "boom" {
		t.Errorf("unrelated error changed: %v", other)
	}
}

func TestDescribe(t *testing.T) {
	base := t.TempDir()
	t.Setenv("PARKER_RUN_DIR", base)
	low := topo()
	low.Nodes["box"].Files = map[string]string{"consul.json": "{\n  \"server\": false\n}\n"}
	writeLab(t, base, low)
	name, text, err := Describe("demo", "box")
	if err != nil || name != "box" {
		t.Fatalf("Describe = %q, %v", name, err)
	}
	for _, want := range []string{"box:", "10.77.0.20", "sleeper:", "consul.json: |", `"server": false`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if _, _, err := Describe("demo", "nope"); err == nil {
		t.Error("unknown node")
	}
}

func TestRoleFromSendsToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Consul-Token") != "mgmt" {
			http.Error(w, "ACL not found", http.StatusForbidden)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Config": map[string]any{"Server": false}})
	}))
	defer srv.Close()
	if got := roleFrom(srv.Client(), srv.URL, nil, "mgmt"); got != "client" {
		t.Errorf("with token: %q", got)
	}
	if got := roleFrom(srv.Client(), srv.URL, nil, ""); got != "" {
		t.Errorf("without token: %q", got)
	}
}

func TestExecEnvTLS(t *testing.T) {
	t.Setenv("PARKER_RUN_DIR", "/run/parker")
	low := topo()
	low.Versions = nil
	low.Nodes["box"].Processes["consul"] = &spec.Process{
		Run:       spec.Command{"consul", "agent"},
		ReadyWhen: &spec.Ready{Consul: &spec.ConsulCheck{Members: ">=2", Token: "mgmt", CAFile: "ca.pem"}},
	}
	_, env := ExecEnv(low, "box", nil, nil)
	for _, want := range []string{"CONSUL_HTTP_TOKEN=mgmt", "CONSUL_HTTP_ADDR=https://127.0.0.1:8501", "CONSUL_CACERT=/run/parker/demo/nodes/box/ca.pem"} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s in %v", want, env)
		}
	}
	// Other nodes keep plain HTTP.
	_, env = ExecEnv(low, "dc1-server-1", nil, nil)
	if slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "CONSUL_CACERT=") }) {
		t.Errorf("CA for a node without TLS: %v", env)
	}
}

func TestResolveNodeSelectors(t *testing.T) {
	low := topo()
	low.Nodes["dc1-server-1"].Labels = &spec.NodeLabels{DC: "dc1", Name: "server-1", Role: "server"}
	low.Nodes["box"].Labels = &spec.NodeLabels{DC: "dc1", Name: "box", Role: "client", Group: "box", Services: []string{"web"}}
	for in, want := range map[string]string{"svc:web": "box", "dc1/servers": "dc1-server-1", "dc1/box": "box"} {
		if got, err := ResolveNode(low, in); err != nil || got != want {
			t.Errorf("ResolveNode(%q) = %q, %v", in, got, err)
		}
	}
	if got, err := ResolveNodes(low, "dc1"); err != nil || len(got) != 2 {
		t.Errorf("ResolveNodes(dc1) = %v, %v", got, err)
	}
	if _, err := ResolveNode(low, "dc1"); err == nil || !strings.Contains(err.Error(), "matches 2 nodes") {
		t.Errorf("dc1 as one node: %v", err)
	}
}

func TestPickLeader(t *testing.T) {
	low := topo()
	low.Nodes["dc1-server-1"].Labels = &spec.NodeLabels{DC: "dc1", Name: "server-1", Role: "server"}
	low.Nodes["dc1-server-2"] = &spec.RawNode{
		Networks: map[string]*spec.Attachment{"lan": {IP: "10.77.0.11"}},
		Labels:   &spec.NodeLabels{DC: "dc1", Name: "server-2", Role: "server"},
	}
	// A cut-off server still names the old leader; the majority wins.
	n, err := pickLeader(low, "dc1", map[string]int{"10.77.0.10:8300": 1, "10.77.0.11:8300": 2}, nil)
	if err != nil || n != "dc1-server-2" {
		t.Errorf("majority: %s %v", n, err)
	}
	if _, err := pickLeader(low, "dc1", map[string]int{}, []error{errors.New("server-1: connection refused")}); err == nil || !strings.Contains(err.Error(), "no raft leader (server-1: connection refused)") {
		t.Errorf("no votes: %v", err)
	}
}

func TestScenarioLabSnapshotAndDC(t *testing.T) {
	base := t.TempDir()
	t.Setenv("PARKER_RUN_DIR", base)
	low := topo()
	low.Nodes["dc1-server-1"].Labels = &spec.NodeLabels{DC: "dc1", Name: "server-1", Role: "server"}
	nd := filepath.Join(base, "demo", "nodes", "dc1-server-1")
	os.MkdirAll(nd, 0o755)
	os.WriteFile(filepath.Join(nd, "consul.log"), []byte("raft: elected\n"), 0o644)
	l := &ScenarioLab{Low: low}
	where, err := l.Snapshot("logs")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(where, "dc1-server-1", "consul.log")); string(b) != "raft: elected\n" {
		t.Errorf("snapshot in %s: %q", where, b)
	}
	if _, err := l.Snapshot("heap"); err == nil {
		t.Error("snapshot heap accepted")
	}
	if dc, err := l.dc(""); err != nil || dc != "dc1" {
		t.Errorf("only dc: %s %v", dc, err)
	}
	if _, err := l.dc("dc2"); err == nil {
		t.Error("unknown dc accepted")
	}
	low.Nodes["box"].Labels = &spec.NodeLabels{DC: "dc2"}
	if _, err := l.dc(""); err == nil || !strings.Contains(err.Error(), "say which dc: (have dc1, dc2)") {
		t.Errorf("two dcs: %v", err)
	}
}

func TestUpgradeOrder(t *testing.T) {
	low := &spec.File{Nodes: map[string]*spec.RawNode{}}
	add := func(n, dc, role string) {
		low.Nodes[n] = &spec.RawNode{Labels: &spec.NodeLabels{DC: dc, Role: role}}
	}
	add("dc1-server-1", "dc1", "server")
	add("dc1-server-2", "dc1", "server")
	add("dc1-server-3", "dc1", "server")
	add("dc2-server-1", "dc2", "server")
	add("dc1-web", "dc1", "client")
	add("dc1-gw", "dc1", "gateway")
	asked := []string{}
	leader := func(dc string) (string, error) {
		asked = append(asked, dc)
		return "dc1-server-1", nil
	}
	got, err := upgradeOrder(low, []string{"dc1-web", "dc1-server-1", "dc2-server-1", "dc1-gw", "dc1-server-3", "dc1-server-2"}, leader)
	if err != nil {
		t.Fatal(err)
	}
	want := "dc1-server-2 dc1-server-3 dc1-server-1 dc2-server-1 dc1-gw dc1-web"
	if strings.Join(got, " ") != want {
		t.Errorf("order = %v, want %s", got, want)
	}
	// A lone server in a dc needs no leader lookup.
	if strings.Join(asked, " ") != "dc1" {
		t.Errorf("asked for leaders of %v", asked)
	}
	if _, err := upgradeOrder(low, []string{"dc1-server-1", "dc1-server-2"}, func(string) (string, error) {
		return "", errors.New("no leader")
	}); err == nil || !strings.Contains(err.Error(), "leader goes last") {
		t.Errorf("err = %v", err)
	}
}

func TestHealthyOn(t *testing.T) {
	srv := func(name, v string, ok bool) api.ServerHealth {
		return api.ServerHealth{Name: name, Version: v, Healthy: ok}
	}
	for _, c := range []struct {
		h    api.OperatorHealthReply
		want string
	}{
		{api.OperatorHealthReply{Healthy: true, Servers: []api.ServerHealth{srv("server-1", "1.22.7", true), srv("server-2", "1.22.6", true)}}, ""},
		{api.OperatorHealthReply{Healthy: true, Servers: []api.ServerHealth{srv("server-1", "1.22.6", true)}}, "still reports 1.22.6"},
		{api.OperatorHealthReply{Healthy: false, Servers: []api.ServerHealth{srv("server-1", "1.22.7", true), srv("server-2", "1.22.6", false)}}, "unhealthy: server-2"},
		{api.OperatorHealthReply{Healthy: true, Servers: []api.ServerHealth{srv("server-2", "1.22.7", true)}}, "doesn't list server-1"},
	} {
		err := healthyOn(&c.h, "server-1", "1.22.7")
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: %v, want %q", c.h, err, c.want)
		}
	}
}

func TestExecEnvAddsCachedPins(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("PARKER_CACHE", cache)
	t.Setenv("PATH", "/usr/bin")
	low := topo()
	low.Versions = map[string]string{"envoy": "1.35.9", "nomad": "1.9.0"} // nothing runs either
	dir := filepath.Join(cache, "envoy", "1.35.9")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "envoy"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	path, _ := ExecEnv(low, "box", nil, nil)
	if path != dir+":/usr/bin" {
		t.Errorf("path %q: want the cached envoy only (nomad isn't cached, nothing fetched)", path)
	}
}

func TestUpNeedsLicense(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("labs are Linux only")
	}
	low := &spec.File{Name: "ent", Versions: map[string]string{"consul": "1.22.7+ent"}}
	_, err := Up(context.Background(), low, Options{Log: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "versions.consul is 1.22.7+ent needs a Consul Enterprise license") {
		t.Errorf("Up without a license: %v", err)
	}
}

func TestMakeRunBasePrivate(t *testing.T) {
	// A base Parker picks itself is made, or tightened to, 0700.
	if os.Geteuid() != 0 {
		state := t.TempDir()
		t.Setenv("PARKER_RUN_DIR", "")
		t.Setenv("XDG_STATE_HOME", state)
		base := filepath.Join(state, "parker", "run")
		if err := os.MkdirAll(base, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := MakeRunBase(); err != nil {
			t.Fatal(err)
		}
		if st, _ := os.Stat(base); st.Mode().Perm() != 0o700 {
			t.Errorf("rootless base mode %o, want 700", st.Mode().Perm())
		}
	}
	// One named by PARKER_RUN_DIR is made 0700 but never changed.
	shared := t.TempDir()
	if err := os.Chmod(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PARKER_RUN_DIR", shared)
	if err := MakeRunBase(); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(shared); st.Mode().Perm() != 0o755 {
		t.Errorf("PARKER_RUN_DIR mode changed to %o", st.Mode().Perm())
	}
	fresh := filepath.Join(shared, "new")
	t.Setenv("PARKER_RUN_DIR", fresh)
	if err := MakeRunBase(); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(fresh); st.Mode().Perm() != 0o700 {
		t.Errorf("new base mode %o, want 700", st.Mode().Perm())
	}
}
