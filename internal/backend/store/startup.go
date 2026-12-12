package store

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// The hint is deliberately independent of Config. A stale settings snapshot
// cannot re-enable it, and the startup probe need not decode config or history.
// Only the literal JSON boolean true is accepted. It conveys no authority.
const skipUACHint = "skip-uac.json"

func HasSkipUACHint(dir string) (bool, error) {
	path := filepath.Join(dir, skipUACHint)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(len("true\n")) {
		return false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(len("true\n")+1)))
	if err != nil {
		return false, err
	}
	return string(b) == "true\n", nil
}

// ClearSkipUACHint is idempotent. A failed handoff disarms subsequent startup
// attempts until the user saves the task settings again.
func ClearSkipUACHint(dir string) error {
	path := filepath.Join(dir, skipUACHint)
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return &os.PathError{Op: "clear startup hint", Path: path, Err: os.ErrInvalid}
		}
		err = os.Remove(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Store) SetSkipUACHint(on bool) error {
	if !on {
		return ClearSkipUACHint(s.dir)
	}
	return writeJSON(filepath.Join(s.dir, skipUACHint), true)
}
