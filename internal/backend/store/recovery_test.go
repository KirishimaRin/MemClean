package store

import (
	"bytes"
	"encoding/json"
	"memclean/internal/backend/memory"
	"os"
	"path/filepath"
	"testing"
)

func putFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func fileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRecoveryIsolationAndBackup(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir)
	configPath := filepath.Join(dir, configFile)
	historyPath := filepath.Join(dir, historyFile)
	cfg := s.Config()
	cfg.Auto.PauseOnFullscreen = false
	if !s.Config().Auto.PauseOnFullscreen {
		t.Fatal("new configs must enable suppression")
	}
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(sampleResult(99)); err != nil {
		t.Fatal(err)
	}
	putFile(t, historyPath, []byte("["))
	s = openTestStore(t, dir)
	if s.Config() != cfg || len(s.History(0)) != 0 || len(s.RecoveryNotices()) != 1 {
		t.Fatal("failed to preserve valid config")
	}
	first := s.RecoveryNotices()[0]
	if err := s.Record(sampleResult(11)); err != nil {
		t.Fatal(err)
	}
	next := cfg
	next.Logging = !next.Logging
	if err := s.UpdateConfig(next); err != nil {
		t.Fatal(err)
	}
	backup := fileBytes(t, configPath+".bak")
	var old Config
	if err := json.Unmarshal(backup, &old); err != nil || old != cfg {
		t.Fatalf("backup: %+v %v", old, err)
	}
	putFile(t, configPath, []byte("null"))
	s = openTestStore(t, dir)
	if s.Config() != DefaultConfig() || len(s.History(0)) != 1 || s.History(1)[0].FreedBytes != 11 || len(s.RecoveryNotices()) != 1 {
		t.Fatal("config corruption damaged history or loaded stale backup")
	}
	if !bytes.Equal(backup, fileBytes(t, configPath+".bak")) {
		t.Fatal("recovery overwrote previous backup")
	}
	putFile(t, configPath, []byte("!"))
	putFile(t, historyPath, []byte("[null]"))
	s = openTestStore(t, dir)
	n := s.RecoveryNotices()
	if s.DataDir() != dir || len(n) != 2 || n[0].File != configFile || n[1].File != historyFile || n[1].BackupPath == first.BackupPath {
		t.Fatalf("combined recovery: %+v", n)
	}
	n[0].File = "mutated"
	if s.RecoveryNotices()[0].File != configFile {
		t.Fatal("notice aliased")
	}
	if err := s.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	if string(fileBytes(t, first.BackupPath)) != "[" {
		t.Fatal("lost earlier backup")
	}
}

func TestConfigBackupFailurePreservesPrimary(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir)
	path := filepath.Join(dir, configFile)
	before := fileBytes(t, path)
	if err := os.Mkdir(path+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	c := s.Config()
	c.Auto.PauseOnFullscreen = false
	if err := s.UpdateConfig(c); err == nil || s.Config() != DefaultConfig() || !bytes.Equal(before, fileBytes(t, path)) {
		t.Fatal("backup failure still published an update")
	}
}

func TestReadErrorIsNotCorruption(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, historyFile)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("unreadable path accepted")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("unreadable directory moved")
	}
}

func TestLegacyWorkingSetOnOpen(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, historyFile)
	data := []byte(`[{"startedAt":"2026-12-11T00:00:00Z","regions":1,"before":{"systemCache":{"used":10,"total":80,"available":70,"percent":12.5}},"after":{"systemWorkingSet":{"currentBytes":4,"peakBytes":85}}}]`)
	putFile(t, p, data)
	s := openTestStore(t, dir)
	records := s.History(0)
	if len(records) != 1 {
		t.Fatal("lost legacy record")
	}
	r := records[0]
	if r.Before.SystemWorkingSet != (memory.WorkingSetStats{CurrentBytes: 10, PeakBytes: 80}) ||
		r.Before.SystemCache != (memory.Usage{Used: 10, Total: 80}) || r.After.SystemCache != (memory.Usage{Used: 4, Total: 85}) ||
		!bytes.Equal(fileBytes(t, p), data) {
		t.Fatal("legacy sample migration")
	}
}
