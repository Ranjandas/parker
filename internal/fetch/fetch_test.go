package fetch

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
)

// testSigner stands in for HashiCorp's release key: it is the only trusted
// key for the test, and signs the fake SHA256SUMS.
func testSigner(t *testing.T) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("test release key", "", "test@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	old := trustedKeys
	trustedKeys = openpgp.EntityList{e}
	t.Cleanup(func() { trustedKeys = old })
	return e
}

func sign(t *testing.T, e *openpgp.Entity, b []byte) []byte {
	t.Helper()
	var sig bytes.Buffer
	if err := openpgp.DetachSign(&sig, e, bytes.NewReader(b), nil); err != nil {
		t.Fatal(err)
	}
	return sig.Bytes()
}

// release tunes what fakeReleases serves.
type release struct {
	badSum bool
	// sig: "" signs with the trusted key, "none" serves no .sig, "other"
	// signs with a key that isn't trusted, "tampered" signs other content.
	sig string
}

// fakeReleases serves product@version like releases.hashicorp.com.
func fakeReleases(t *testing.T, product, version string, content []byte, badSum bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	return fakeRelease(t, product, version, content, release{badSum: badSum})
}

func fakeRelease(t *testing.T, product, version string, content []byte, rel release) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	key := testSigner(t)
	badSum := rel.badSum
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.Create(product)
	w.Write(content)
	zw.Close()
	sum := sha256.Sum256(zbuf.Bytes())
	hexsum := hex.EncodeToString(sum[:])
	if badSum {
		hexsum = strings.Repeat("0", 64)
	}
	zipName := fmt.Sprintf("%s_%s_%s_%s.zip", product, version, runtime.GOOS, runtime.GOARCH)
	var downloads atomic.Int32
	mux := http.NewServeMux()
	sums := []byte(fmt.Sprintf("%s  other.zip\n%s  %s\n", strings.Repeat("1", 64), hexsum, zipName))
	var sig []byte
	switch rel.sig {
	case "":
		sig = sign(t, key, sums)
	case "other":
		other, err := openpgp.NewEntity("someone else", "", "x@example.com", nil)
		if err != nil {
			t.Fatal(err)
		}
		sig = sign(t, other, sums)
	case "tampered":
		sig = sign(t, key, append([]byte("x"), sums...))
	}
	sumsPath := fmt.Sprintf("/%s/%s/%s_%s_SHA256SUMS", product, version, product, version)
	mux.HandleFunc(sumsPath, func(w http.ResponseWriter, r *http.Request) {
		w.Write(sums)
	})
	mux.HandleFunc(sumsPath+".sig", func(w http.ResponseWriter, r *http.Request) {
		if sig == nil {
			http.NotFound(w, r)
			return
		}
		w.Write(sig)
	})
	mux.HandleFunc(fmt.Sprintf("/%s/%s/%s", product, version, zipName), func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		w.Write(zbuf.Bytes())
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("PARKER_RELEASES_URL", srv.URL+"/")
	t.Setenv("PARKER_CACHE", t.TempDir())
	return srv, &downloads
}

func TestBinaryDownloadsVerifiesAndCaches(t *testing.T) {
	_, downloads := fakeReleases(t, "consul", "1.22.7", []byte("#!/bin/sh\necho consul\n"), false)
	var log bytes.Buffer
	bin, err := Binary("consul", "1.22.7", &log)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(CacheDir(), "consul", "1.22.7", "consul"); bin != want {
		t.Errorf("path %q, want %q", bin, want)
	}
	st, err := os.Stat(bin)
	if err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("binary not executable: %v %v", st, err)
	}
	if !strings.Contains(log.String(), "fetching consul 1.22.7") {
		t.Errorf("log %q", log.String())
	}
	// Second call: cache hit, no download, no log.
	if _, err := Binary("consul", "1.22.7", io.Discard); err != nil {
		t.Fatal(err)
	}
	if downloads.Load() != 1 {
		t.Errorf("downloads = %d, want 1", downloads.Load())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(bin), "*")); len(left) != 1 {
		t.Errorf("temp files left behind: %v", left)
	}
}

func TestBinaryChecksumMismatch(t *testing.T) {
	fakeReleases(t, "consul", "1.22.7", []byte("x"), true)
	_, err := Binary("consul", "1.22.7", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(CacheDir(), "consul", "1.22.7", "consul")); err == nil {
		t.Error("bad download was cached")
	}
}

func TestBinaryUnknownVersion(t *testing.T) {
	fakeReleases(t, "consul", "1.22.7", []byte("x"), false)
	_, err := Binary("consul", "9.9.9", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "is the version right?") {
		t.Fatalf("err = %v", err)
	}
}

func TestBinaryLocalPath(t *testing.T) {
	f := filepath.Join(t.TempDir(), "consul")
	os.WriteFile(f, nil, 0o755)
	if got, err := Binary("consul", "path:"+f, io.Discard); err != nil || got != f {
		t.Errorf("path: = %q, %v", got, err)
	}
	if _, err := Binary("consul", "path:/nonexistent/consul", io.Discard); err == nil {
		t.Error("missing local binary accepted")
	}
}

func TestCacheDir(t *testing.T) {
	t.Setenv("PARKER_CACHE", "/x/cache")
	if CacheDir() != "/x/cache" {
		t.Error("PARKER_CACHE ignored")
	}
	t.Setenv("PARKER_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "/y")
	t.Setenv("SUDO_USER", "")
	if got := CacheDir(); got != "/y/parker" {
		t.Errorf("CacheDir = %q", got)
	}
	// Root under sudo keeps a root-owned cache, not the user's.
	t.Setenv("SUDO_USER", "someone")
	want := "/y/parker"
	if os.Geteuid() == 0 {
		want = RootCacheDir
	}
	if got := CacheDir(); got != want {
		t.Errorf("under sudo CacheDir = %q, want %q", got, want)
	}
}

func TestCached(t *testing.T) {
	t.Setenv("PARKER_CACHE", t.TempDir())
	if _, ok := Cached("envoy", "1.35.9"); ok {
		t.Fatal("empty cache says cached")
	}
	dir := filepath.Join(CacheDir(), "envoy", "1.35.9")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "envoy"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p, ok := Cached("envoy", "1.35.9"); !ok || p != filepath.Join(dir, "envoy") {
		t.Errorf("Cached = %q %v", p, ok)
	}
	if p, ok := Cached("envoy", "path:"+filepath.Join(dir, "envoy")); !ok || p != filepath.Join(dir, "envoy") {
		t.Errorf("path: build = %q %v", p, ok)
	}
	if _, ok := Cached("envoy", "path:/nope"); ok {
		t.Error("missing path: build says cached")
	}
}

func TestBinarySignature(t *testing.T) {
	for sig, want := range map[string]string{
		"none":     "a mirror must carry the .sig files too",
		"other":    "signature not from HashiCorp's release keys",
		"tampered": "signature not from HashiCorp's release keys",
	} {
		t.Run(sig, func(t *testing.T) {
			_, downloads := fakeRelease(t, "consul", "1.22.7", []byte("x"), release{sig: sig})
			_, err := Binary("consul", "1.22.7", io.Discard)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want %q", err, want)
			}
			if downloads.Load() != 0 {
				t.Error("zip downloaded before the signature was checked")
			}
		})
	}
}

// Real SHA256SUMS from releases.hashicorp.com check out against the
// embedded keys: the release key (Consul, newer Envoy) and the package
// signing key (most Envoy builds). A changed byte doesn't.
func TestVerifyHashiCorpReleases(t *testing.T) {
	for _, n := range []string{"consul_1.20.0", "envoy_1.35.3", "envoy_1.40.2"} {
		sums, err := os.ReadFile(filepath.Join("testdata", n+"_SHA256SUMS"))
		if err != nil {
			t.Fatal(err)
		}
		sig, err := os.ReadFile(filepath.Join("testdata", n+"_SHA256SUMS.sig"))
		if err != nil {
			t.Fatal(err)
		}
		if err := verify(sums, sig); err != nil {
			t.Errorf("%s: %v", n, err)
		}
		sums[0] ^= 1
		if err := verify(sums, sig); err == nil {
			t.Errorf("%s: changed SHA256SUMS verified", n)
		}
	}
}

// asRootOwner makes the test's own user stand in for root, so the checks a
// root daemon makes apply.
func asRootOwner(t *testing.T) {
	old := cacheOwner
	cacheOwner = func() (int, bool) { return os.Geteuid(), true }
	t.Cleanup(func() { cacheOwner = old })
}

// As root, a cached binary another user could have changed is fetched
// again, and a cache dir another user can write is refused.
func TestBinaryRefetchesUntrustedCache(t *testing.T) {
	_, downloads := fakeRelease(t, "consul", "1.22.7", []byte("#!/bin/sh\necho consul\n"), release{})
	asRootOwner(t)
	bin, err := Binary("consul", "1.22.7", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// Someone swaps the binary through a group/world-writable file.
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho evil\n"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bin, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, ok := Cached("consul", "1.22.7"); ok {
		t.Error("Cached accepts a world-writable binary")
	}
	var log bytes.Buffer
	if _, err := Binary("consul", "1.22.7", &log); err != nil {
		t.Fatal(err)
	}
	if downloads.Load() != 2 || !strings.Contains(log.String(), "fetching it again") {
		t.Errorf("downloads %d, log %q", downloads.Load(), log.String())
	}
	if b, _ := os.ReadFile(bin); !strings.Contains(string(b), "echo consul") {
		t.Errorf("binary is %q", b)
	}
	if st, _ := os.Stat(bin); st.Mode().Perm()&0o022 != 0 {
		t.Errorf("binary mode %o", st.Mode().Perm())
	}

	// A version dir others can write is refused outright.
	if err := os.Chmod(filepath.Dir(bin), 0o777); err != nil {
		t.Fatal(err)
	}
	_, err = Binary("consul", "1.22.7", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "writable by other users") || !strings.Contains(err.Error(), "won't use this cache") {
		t.Errorf("err = %v", err)
	}
	if _, ok := Cached("consul", "1.22.7"); ok {
		t.Error("Cached accepts a binary in a world-writable dir")
	}
}

func TestOwned(t *testing.T) {
	uid := os.Geteuid()
	top := t.TempDir()
	if err := os.Chmod(top, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "cache", "consul", "1.0.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "consul")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := owned(bin, top, uid); err != nil {
		t.Fatalf("clean cache: %v", err)
	}
	// A sticky world-writable dir above is fine, like /tmp.
	if err := os.Chmod(top, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := owned(bin, top, uid); err != nil {
		t.Errorf("sticky top: %v", err)
	}
	if err := os.Chmod(filepath.Join(top, "cache"), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := owned(bin, top, uid); err == nil || !strings.Contains(err.Error(), "writable by other users") {
		t.Errorf("group-writable cache: %v", err)
	}
	os.Chmod(filepath.Join(top, "cache"), 0o755)
	if uid == 0 {
		if err := owned(bin, top, 12345); err != nil {
			t.Errorf("root-owned is always fine: %v", err)
		}
	} else if err := owned(bin, top, uid+1); err == nil || !strings.Contains(err.Error(), "owned by uid") {
		t.Errorf("other owner: %v", err)
	}
	// A symlink out of the cache is checked where it lands.
	out := filepath.Join(t.TempDir(), "consul")
	if err := os.WriteFile(out, nil, 0o777); err != nil {
		t.Fatal(err)
	}
	os.Chmod(out, 0o777)
	link := filepath.Join(dir, "linked")
	if err := os.Symlink(out, link); err != nil {
		t.Fatal(err)
	}
	if err := owned(link, top, uid); err == nil {
		t.Error("symlink to a world-writable file accepted")
	}
}
