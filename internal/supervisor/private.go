package supervisor

import (
	"os"
	"path/filepath"
)

// A lab's run dir holds its secrets: the ACL management token and gossip
// key in consul.json, the CA and server keys, Vault's unseal keys and root
// token, and topology.yaml with all of them again. Only the daemon's user
// may read it, so run dirs are 0700 and files in them 0600.
const (
	PrivateDirMode  os.FileMode = 0o700
	PrivateFileMode os.FileMode = 0o600
)

// PrivateDir makes dir (and any missing parents) and sets it to 0700, so a
// dir left from an older Parker with looser bits is tightened too.
func PrivateDir(dir string) error {
	if err := os.MkdirAll(dir, PrivateDirMode); err != nil {
		return err
	}
	return os.Chmod(dir, PrivateDirMode)
}

// WritePrivate writes a 0600 file, tightening one that was already there:
// os.WriteFile keeps the mode of an existing file.
func WritePrivate(path string, b []byte) error {
	if err := os.WriteFile(path, b, PrivateFileMode); err != nil {
		return err
	}
	return os.Chmod(path, PrivateFileMode)
}

// OpenLog opens a log for appending, 0600.
func OpenLog(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, PrivateFileMode)
	if err != nil {
		return nil, err
	}
	_ = f.Chmod(PrivateFileMode)
	return f, nil
}

// writeNodeFiles writes a node's files under dir, with vars replaced. A file
// may sit in a subdirectory (data/.keep makes data/).
func writeNodeFiles(dir string, files map[string]string, replace func(string) string) error {
	if err := PrivateDir(dir); err != nil {
		return err
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), PrivateDirMode); err != nil {
			return err
		}
		if err := WritePrivate(path, []byte(replace(content))); err != nil {
			return err
		}
	}
	return nil
}
