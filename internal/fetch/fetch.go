// Package fetch downloads pinned HashiCorp binaries into a local cache. Each
// download is checked against the release's SHA256SUMS, and SHA256SUMS
// against its signature by HashiCorp's release keys.
package fetch

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// RootCacheDir is where Parker caches binaries when it runs as root under
// sudo: a root-owned dir, so that nothing the invoking user runs can swap a
// binary that root will run next.
const RootCacheDir = "/var/cache/parker"

// CacheDir is $PARKER_CACHE, else /var/cache/parker for root under sudo,
// else the user's cache dir + /parker.
func CacheDir() string {
	if d := os.Getenv("PARKER_CACHE"); d != "" {
		return d
	}
	root := os.Geteuid() == 0
	if root && os.Getenv("SUDO_USER") != "" {
		return RootCacheDir
	}
	d, err := os.UserCacheDir()
	if err != nil {
		if root {
			return RootCacheDir
		}
		d = os.TempDir()
	}
	return filepath.Join(d, "parker")
}

// releasesURL is PARKER_RELEASES_URL (a mirror laid out like
// releases.hashicorp.com), else releases.hashicorp.com.
func releasesURL() string {
	if u := os.Getenv("PARKER_RELEASES_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "https://releases.hashicorp.com"
}

// cacheOwner is who must own the cache, and its binaries, for Parker to run
// them: root, when Parker runs as root. Any other user runs only what it
// could have run itself, so its cache isn't checked.
var cacheOwner = func() (uid int, check bool) { return 0, os.Geteuid() == 0 }

// Cached returns the path of product@version if it is already there (or a
// path: build that exists), without downloading. As root, a cached binary
// that another user could have changed doesn't count.
func Cached(product, version string) (string, bool) {
	p, ok := strings.CutPrefix(version, "path:")
	if !ok {
		p = filepath.Join(CacheDir(), product, version, product)
	}
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	if uid, check := cacheOwner(); check && !ok && owned(p, filepath.Dir(CacheDir()), uid) != nil {
		return "", false
	}
	return p, true
}

// Binary returns the path of product@version, downloading it if needed.
// version may be "path:/abs/binary" to use a local build, which is run as
// it is.
func Binary(product, version string, log io.Writer) (string, error) {
	if p, ok := strings.CutPrefix(version, "path:"); ok {
		if _, err := os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}
	dir := filepath.Join(CacheDir(), product, version)
	bin := filepath.Join(dir, product)
	uid, check := cacheOwner()
	top := filepath.Dir(CacheDir())
	if _, err := os.Stat(bin); err == nil {
		if !check {
			return bin, nil
		}
		if err := owned(dir, top, uid); err != nil {
			return "", refuse(err)
		}
		if err := owned(bin, bin, uid); err == nil {
			return bin, nil
		}
		// The dir is root's but the binary isn't: fetch a fresh one.
		fmt.Fprintf(log, "%s could have been changed by another user; fetching it again\n", bin)
		if err := os.Remove(bin); err != nil {
			return "", err
		}
	}
	fmt.Fprintf(log, "fetching %s %s ...\n", product, version)

	base := fmt.Sprintf("%s/%s/%s", releasesURL(), product, version)
	zipName := fmt.Sprintf("%s_%s_%s_%s.zip", product, version, runtime.GOOS, runtime.GOARCH)

	want, err := checksum(base+fmt.Sprintf("/%s_%s_SHA256SUMS", product, version), zipName)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if check {
		if err := owned(dir, top, uid); err != nil {
			return "", refuse(err)
		}
	}
	tmp, err := os.CreateTemp(dir, "dl-*.zip")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	resp, err := http.Get(base + "/" + zipName)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("download %s: %s", zipName, resp.Status)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return "", fmt.Errorf("%s: checksum mismatch (got %s, want %s)", zipName, got, want)
	}

	zr, err := zip.OpenReader(tmp.Name())
	if err != nil {
		return "", err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != product {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		defer rc.Close()
		part := bin + ".part"
		_ = os.Remove(part)
		out, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(out, rc); err != nil {
			out.Close()
			return "", err
		}
		out.Close()
		return bin, os.Rename(part, bin)
	}
	return "", fmt.Errorf("%s: no %q in archive", zipName, product)
}

func refuse(err error) error {
	return fmt.Errorf("%w: Parker runs these binaries as root, so it won't use this cache; "+
		"use one only root can write (unset PARKER_CACHE for %s)", err, RootCacheDir)
}

// checksum fetches a release's SHA256SUMS and its signature, checks the
// signature, and returns file's checksum.
func checksum(url, file string) (string, error) {
	sums, err := get(url, "(is the version right?)")
	if err != nil {
		return "", err
	}
	sig, err := get(url+".sig", "(a mirror must carry the .sig files too)")
	if err != nil {
		return "", err
	}
	if err := verify(sums, sig); err != nil {
		return "", fmt.Errorf("%s: %w", url, err)
	}
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && f[1] == file {
			return f[0], nil
		}
	}
	return "", fmt.Errorf("%s: no checksum for %s", url, file)
}

// get reads a small release file.
func get(url, hint string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s %s", url, resp.Status, hint)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, errors.New(url + ": empty")
	}
	return b, nil
}
