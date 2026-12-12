package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/scheduler"
	"memclean/internal/backend/store"
)

func TestServiceRecoveryAndDefaultDir(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	dir := filepath.Join(base, "MemClean")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer Close(s)
	notes := s.RecoveryNotices()
	if s.DataDir() != dir || s.dataDir != "" || len(notes) != 1 || notes[0].File != "config.json" || notes[0].BackupPath == "" || s.Config() != store.DefaultConfig() {
		t.Fatalf("recovery: %+v", notes)
	}
	if len(s.relaunchArgs()) != 2 {
		t.Fatal("default path leaked into handoff")
	}
}

func TestServiceProcessQueryAndClearHistory(t *testing.T) {
	s := openTest(t, func() (memory.Stats, error) { return memory.Stats{}, nil }, func(memory.Region) error { return nil })
	if s.DataDir() == "" || s.DataDir() != s.dataDir || len(s.RecoveryNotices()) != 0 {
		t.Fatal("custom dir")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.TopProcesses(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if rows, err := s.TopProcesses(t.Context(), 2); err != nil || len(rows) < 1 || len(rows) > 2 {
		t.Fatalf("count=%d, err=%v", len(rows), err)
	}
	if _, err := s.Clean(t.Context(), uint32(memory.WorkingSet)); err != nil {
		t.Fatal(err)
	}
	ch, off := Subscribe(s)
	defer off()
	s.cleanMu.Lock()
	busy := s.ClearHistory()
	s.cleanMu.Unlock()
	if !errors.Is(busy, scheduler.ErrBusy) || len(ch) != 0 || len(s.History(0)) != 1 {
		t.Fatal("concurrent clear")
	}
	if err := s.ClearHistory(); err != nil || len(s.History(0)) != 0 || len(ch) != 1 || (<-ch).Kind != "history_cleared" {
		t.Fatalf("clear: %v", err)
	}
	if err := os.Mkdir(filepath.Join(s.DataDir(), "clean.jsonl.1"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearHistory(); !errors.Is(err, store.ErrLogClear) || len(ch) != 1 || (<-ch).Kind != "history_cleared" {
		t.Fatalf("partial clear: %v", err)
	}
	if _, err := s.Clean(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if (<-ch).Kind != "clean" || len(s.History(0)) != 1 {
		t.Fatal("clean after clear")
	}
	Close(s)
	if err := s.ClearHistory(); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.TopProcesses(t.Context(), 5); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// Use a pre-existing valid data directory. Do not include first-run disk writes,
// process enumeration, UI creation or scheduled task discovery in this benchmark.
func BenchmarkOpenClose(b *testing.B) {
	dir := b.TempDir()
	if _, err := store.Open(dir); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		s, err := Open(dir)
		if err != nil {
			b.Fatal(err)
		}
		Close(s)
	}
}
