package webui

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The vendored xterm.js files must match the versions and sums in their
// README, so nobody edits them by accident and an update records what it
// brought in.
func TestVendoredXterm(t *testing.T) {
	dir := filepath.Join("static", "vendor", "xterm")
	readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("(?m)^\\| `([^`]+)` \\|.*\\| `([0-9a-f]{64})` \\|$")
	rows := row.FindAllStringSubmatch(string(readme), -1)
	if len(rows) == 0 {
		t.Fatal("no files listed in vendor/xterm/README.md")
	}
	listed := map[string]bool{"README.md": true, "LICENSE": true}
	for _, m := range rows {
		listed[m[1]] = true
		b, err := os.ReadFile(filepath.Join(dir, m[1]))
		if err != nil {
			t.Errorf("%s: %v", m[1], err)
			continue
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != m[2] {
			t.Errorf("%s: sha256 %s, README says %s", m[1], got, m[2])
		}
		if strings.Contains(string(b), "sourceMappingURL") {
			t.Errorf("%s still points at a source map we don't ship", m[1])
		}
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if !listed[e.Name()] {
			t.Errorf("%s isn't listed in vendor/xterm/README.md", e.Name())
		}
	}
}

func TestTerminalScriptsServed(t *testing.T) {
	h, _ := newTest(t)
	for f, want := range map[string]string{
		"/term.js":                         "ParkerTerm",
		"/vendor/xterm/xterm.js":           "Terminal",
		"/vendor/xterm/xterm.css":          ".xterm",
		"/vendor/xterm/addon-fit.js":       "FitAddon",
		"/vendor/xterm/addon-unicode11.js": "Unicode11Addon",
		"/vendor/xterm/addon-web-links.js": "WebLinksAddon",
	} {
		w := do(h, "GET", f, "", nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d", f, w.Code)
		}
	}
}
