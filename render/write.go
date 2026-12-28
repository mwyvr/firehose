package render

import (
	"os"
	"path/filepath"

	"github.com/mwyvr/firehose"
)

// mkdirPublic creates dir and any missing parents, readable by the web server
// whatever the umask. Existing directories stay as they are.
func mkdirPublic(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := mkdirPublic(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		if os.IsExist(err) {
			return nil
		}
		return err
	}
	return os.Chmod(dir, 0o755)
}

// atomicWrite writes a file under a temporary name and renames it, so nobody sees
// half a page. It is readable by all, as the web server runs as another user.
func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := mkdirPublic(dir); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "render: mkdir %s: %v", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".firehose-*")
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "render: temp file in %s: %v", dir, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return firehose.Errorf(firehose.EINTERNAL, "render: write %s: %v", tmpName, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return firehose.Errorf(firehose.EINTERNAL, "render: chmod %s: %v", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "render: close %s: %v", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "render: rename to %s: %v", path, err)
	}
	return nil
}
