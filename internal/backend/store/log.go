package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	logFile     = "clean.jsonl"
	LogMaxBytes = 2 << 20
)

var ErrLogClear = errors.New("history cleared, log cleanup failed")

// logSize rejects links and directories, even during cleanup.
func logSize(path string) (int64, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%s is not a regular file", path)
	}
	return info.Size(), nil
}

// appendLog runs under Store.mu, after committing history.json.
func appendLog(path string, r CleanResult) error {
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if len(line) > LogMaxBytes {
		return errors.New("log entry exceeds file size limit")
	}
	size, err := logSize(path)
	if err != nil {
		return err
	}
	if size > LogMaxBytes-int64(len(line)) {
		if err := rotateLog(path, size); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(line)
	return errors.Join(err, f.Close())
}

func rotateLog(path string, size int64) error {
	rotated := path + ".1"
	if _, err := logSize(rotated); err != nil {
		return err
	}
	if size <= LogMaxBytes {
		return os.Rename(path, rotated)
	}

	// A pre-limit file may be arbitrarily large. Keep at most a bounded
	// tail of complete lines, with one preceding byte to detect a boundary.
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	tail := make([]byte, LogMaxBytes+1)
	_, err = f.ReadAt(tail, size-int64(len(tail)))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	_, tail, _ = bytes.Cut(tail, []byte{'\n'})
	tail = tail[:bytes.LastIndexByte(tail, '\n')+1]
	if err := writeAtomic(rotated, func(f *os.File) error {
		_, err := f.Write(tail)
		return err
	}); err != nil {
		return err
	}
	return os.Remove(path)
}

// ClearHistory removes the two active log generations, even when logging
// has since been disabled. Recovery backups are intentionally independent.
func (s *Store) ClearHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.blocked[historyFile]; err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(s.dir, historyFile), []CleanResult{}); err != nil {
		return err
	}
	s.history = nil
	path := filepath.Join(s.dir, logFile)
	if err := errors.Join(removeLog(path), removeLog(path+".1")); err != nil {
		return fmt.Errorf("%w: %w", ErrLogClear, err)
	}
	return nil
}

func removeLog(path string) error {
	if _, err := logSize(path); err != nil {
		return err
	}
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
