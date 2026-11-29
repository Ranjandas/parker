package fetch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// owned checks that path, and each dir above it up to and including top,
// is owned by uid (or root) and can't be written by group or others. A
// sticky dir such as /tmp may be world-writable, since nobody else can
// rename or remove what's in it. Symlinks are followed first.
func owned(path, top string, uid int) error {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if t, err := filepath.EvalSymlinks(top); err == nil {
		top = t
	}
	if !isUnder(p, top) {
		// A symlink out of the cache: check where it lands, and its dir.
		top = filepath.Dir(p)
	}
	for {
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s: can't read its owner", p)
		}
		if int(sys.Uid) != uid && sys.Uid != 0 {
			return fmt.Errorf("%s is owned by uid %d", p, sys.Uid)
		}
		m := st.Mode()
		if m.Perm()&0o022 != 0 && !(m.IsDir() && m&os.ModeSticky != 0) {
			return fmt.Errorf("%s is writable by other users (mode %o)", p, m.Perm())
		}
		if p == top || filepath.Dir(p) == p {
			return nil
		}
		p = filepath.Dir(p)
	}
}

// isUnder reports whether p is top or inside it.
func isUnder(p, top string) bool {
	rel, err := filepath.Rel(top, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}
