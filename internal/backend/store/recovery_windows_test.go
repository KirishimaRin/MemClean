package store

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRecoveryWhenOriginalCannotBeMoved(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{configFile, historyFile} {
		path := filepath.Join(dir, name)
		putFile(t, path, []byte("!"))
		h, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
	}
	s := openTestStore(t, dir)
	notes := s.RecoveryNotices()
	if len(notes) != 2 || s.Config() != DefaultConfig() || len(s.History(0)) != 0 {
		t.Fatalf("fallback: %+v", notes)
	}
	for _, n := range notes {
		if n.BackupPath != "" || n.Warning == "" {
			t.Fatalf("incorrect warning: %+v", n)
		}
	}
	if s.UpdateConfig(DefaultConfig()) == nil || s.Record(sampleResult(4)) == nil || s.ClearHistory() == nil {
		t.Fatal("unisolated file writable")
	}
	for _, name := range []string{configFile, historyFile} {
		if string(fileBytes(t, filepath.Join(dir, name))) != "!" {
			t.Fatal("overwrote unisolated data")
		}
	}
}
