package supervisor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestWriteNodeFilesPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nodes", "server-1")
	files := map[string]string{
		"consul.json":    `{"acl":{"tokens":{"initial_management":"${TOKEN}"}}}`,
		"server-key.pem": "key",
		"data/.keep":     "",
	}
	if err := writeNodeFiles(dir, files, strings.NewReplacer("${TOKEN}", "s3cret").Replace); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dir, filepath.Join(dir, "data")} {
		if m := mode(t, d); m != 0o700 {
			t.Errorf("%s: mode %o, want 700", d, m)
		}
	}
	for name := range files {
		if m := mode(t, filepath.Join(dir, name)); m != 0o600 {
			t.Errorf("%s: mode %o, want 600", name, m)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "consul.json")); !strings.Contains(string(b), "s3cret") {
		t.Errorf("vars not replaced: %s", b)
	}
}

// A lab resumed from an older Parker had 0755 dirs and 0644 files; writing
// it again tightens them.
func TestPrivateTightensExisting(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "lab")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "consul.json")
	if err := os.WriteFile(f, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(f, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, dir); m != 0o700 {
		t.Errorf("dir mode %o, want 700", m)
	}
	if m := mode(t, f); m != 0o600 {
		t.Errorf("file mode %o, want 600", m)
	}
	log := filepath.Join(dir, "consul.log")
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lf, err := OpenLog(log)
	if err != nil {
		t.Fatal(err)
	}
	lf.Close()
	if m := mode(t, log); m != 0o600 {
		t.Errorf("log mode %o, want 600", m)
	}
}
