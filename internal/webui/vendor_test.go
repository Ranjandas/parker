package webui

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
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
		"/termpanel.js":                    "const TP",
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

// The page loads the engine before term.js, and the panel after app.js
// (it uses app.js's state and dialogs; app.js calls it only once running).
func TestIndexLoadsTerminal(t *testing.T) {
	h, _ := newTest(t)
	page := do(h, "GET", "/", "", nil).Body.String()
	order := []string{`href="vendor/xterm/xterm.css"`, `src="vendor/xterm/xterm.js"`, `src="vendor/xterm/addon-fit.js"`, `src="term.js"`, `src="app.js"`, `src="termpanel.js"`}
	at := -1
	for _, s := range order {
		i := strings.Index(page, s)
		if i < 0 {
			t.Fatalf("index.html doesn't load %s", s)
		}
		if i < at {
			t.Errorf("index.html loads %s too early", s)
		}
		at = i
	}
}

// Every script of the page parses (node --check), so a typo can't blank
// the UI. Skipped without node.
func TestScriptsParse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	files, _ := filepath.Glob(filepath.Join("static", "*.js"))
	for _, f := range files {
		if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", f, err, out)
		}
	}
}
