package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"memclean/internal/backend/memory"
)

func openTestStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func sampleResult(i int) CleanResult {
	return CleanResult{StartedAt: time.Unix(int64(i), 0).UTC(), Trigger: "manual",
		Regions: memory.WorkingSet, FreedBytes: uint64(i),
		Items: []RegionResult{{Region: memory.WorkingSet, Status: "success"}}}
}

func TestNewConfigWritesTransparentBorderlessTray(t *testing.T) {
	dir := t.TempDir()
	openTestStore(t, dir)
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Tray map[string]json.RawMessage `json:"tray"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if string(saved.Tray["transparentBg"]) != "true" || string(saved.Tray["showBorder"]) != "false" {
		t.Fatalf("unexpected tray defaults in config.json: %s", data)
	}
}

func TestConfigDefaultsAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	// Older files lack some of the fields. Explicit false must stay false.
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"confirmClean":false,"auto":{"thresholdEnabled":true},"tray":{"transparentBg":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	s := openTestStore(t, dir)
	want := DefaultConfig()
	want.ConfirmClean, want.Auto.ThresholdEnabled = false, true
	want.Tray.TransparentBg = false
	if got := s.Config(); got != want {
		t.Fatalf("migrated config = %+v", got)
	}
	want.Auto.IntervalMinutes = 17
	want.Tray.DangerColor = "#Ee0000"
	want.Regions = memory.SystemFileCache | memory.StandbyList
	if err := s.UpdateConfig(want); err != nil {
		t.Fatal(err)
	}
	if got := openTestStore(t, dir).Config(); got != want {
		t.Fatalf("reopened config = %+v", got)
	}
}

func TestFlatConfigMigrationAndSave(t *testing.T) {
	const legacy = `{
		"version":1,"workingSet":true,"lowStandby":false,"fileCache":false,
		"standby":true,"closeToTray":true,"hotkey":false
	}`
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	s := openTestStore(t, dir)
	want := DefaultConfig()
	want.Regions = memory.WorkingSet | memory.StandbyList
	want.Hotkey.Enabled = false
	if got := s.Config(); got != want {
		t.Fatalf("loaded flat config = %+v, want %+v", got, want)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != legacy {
		t.Fatalf("Open changed existing config: %q, %v", data, err)
	}
	want.General.CloseToTray = false
	if err := s.UpdateConfig(want); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	for _, oldKey := range []string{"version", "workingSet", "lowStandby", "fileCache", "standby", "closeToTray"} {
		if _, found := saved[oldKey]; found {
			t.Errorf("explicit save retained obsolete key %q", oldKey)
		}
	}
	var savedHotkey HotkeyConfig
	if err := json.Unmarshal(saved["hotkey"], &savedHotkey); err != nil || savedHotkey != want.Hotkey {
		t.Fatalf("saved hotkey = %s, want %+v: %v", saved["hotkey"], want.Hotkey, err)
	}
	if got := openTestStore(t, dir).Config(); got != want {
		t.Fatalf("reopened config = %+v, want %+v", got, want)
	}
}

func TestDiskConfigCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		set  func(*Config)
	}{
		{
			"skip unknown values including null",
			`{"version":2,"future":{"entries":[null,{"v":null}]},"tray":{"next":null,"showPercent":false},"notifications":false}`,
			func(c *Config) { c.Notifications, c.Tray.ShowPercent = false, false },
		},
		{
			"partial flat config inherits untouched defaults",
			`{"version":1,"fileCache":false,"closeToTray":false}`,
			func(c *Config) {
				c.Regions &^= memory.SystemFileCache
				c.General.CloseToTray = false
			},
		},
		{
			"current values override trailing flat aliases",
			`{"regions":64,"workingSet":true,"general":{"closeToTray":false},"closeToTray":true}`,
			func(c *Config) {
				c.Regions = memory.RegistryCache
				c.General.CloseToTray = false
			},
		},
		{
			"repeated sections merge in source order ignoring case",
			`{"GENERAL":{"Theme":"dark","closeToTray":false},"general":{"THEME":"light","startMinimized":true}}`,
			func(c *Config) {
				c.General.Theme = "light"
				c.General.CloseToTray = false
				c.General.StartMinimized = true
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			want := DefaultConfig()
			tc.set(&want)
			if got := openTestStore(t, dir).Config(); got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestRejectedUpdatePreservesConfig(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir)
	for _, mutate := range []func(*Config){
		func(c *Config) { c.Regions = 0 },
		func(c *Config) { c.Regions = memory.All + 1 },
		func(c *Config) { c.Auto.ThresholdPercent = 101 },
		func(c *Config) { c.Auto.IntervalMinutes = 153722868 },
		func(c *Config) { c.Auto.CooldownSeconds = 0 },
		func(c *Config) { c.DangerPercent = c.WarningPercent },
		func(c *Config) { c.Tray.NormalColor = "#00?000" },
		func(c *Config) { c.Tray.RefreshIntervalMs = 249 },
		func(c *Config) { c.Tray.DoubleClickAction = "other" },
		func(c *Config) { c.Hotkey.Modifiers = 16 },
		func(c *Config) { c.Hotkey.Enabled = true; c.Hotkey.VirtualKey = 0 },
	} {
		cfg := s.Config()
		mutate(&cfg)
		if err := s.UpdateConfig(cfg); err == nil {
			t.Fatalf("accepted invalid config %+v", cfg)
		}
	}
	if s.Config() != DefaultConfig() || openTestStore(t, dir).Config() != DefaultConfig() {
		t.Fatal("rejected update changed config")
	}
}

func TestOpenPreservesCorruptFiles(t *testing.T) {
	for _, test := range []struct{ file, data string }{
		{"config.json", "{"}, {"config.json", "null"}, {"config.json", `{"regions":null}`},
		{"config.json", `{"regions":0}`}, {"config.json", "{} {}"}, {"config.json", `{"typo":true}`},
		{"config.json", `{"version":1,"foreignApp":{"message":"hello"}}`}, {"config.json", "[]"},
		{"config.json", `{"tray":{"transparentBg":null}}`}, {"config.json", `{"hotkey":"enabled"}`},
		{"history.json", "null"}, {"history.json", "[null]"}, {"history.json", "["},
		{"history.json", `[{"startedAt":"2026-12-11T00:00:00Z","regions":1,"extra":1}]`},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, test.file)
		if err := os.WriteFile(path, []byte(test.data), 0600); err != nil {
			t.Fatal(err)
		}
		s := openTestStore(t, dir)
		notices := s.RecoveryNotices()
		if s.Config() != DefaultConfig() || len(s.History(0)) != 0 || len(notices) != 1 || notices[0].File != test.file ||
			!strings.HasPrefix(notices[0].BackupPath, path+".corrupt-") || !strings.HasSuffix(notices[0].BackupPath, ".bak") || notices[0].Warning != "" {
			t.Fatalf("recovery of %s with %s: %+v", path, test.data, notices)
		}
		data, err := os.ReadFile(notices[0].BackupPath)
		if err != nil || string(data) != test.data {
			t.Fatalf("corrupt file changed: %v", err)
		}
		if data, err := os.ReadFile(path); err != nil || !json.Valid(data) {
			t.Fatalf("replacement: %s, %v", data, err)
		}
		again := openTestStore(t, dir)
		if len(again.RecoveryNotices()) != 0 || again.Config() != DefaultConfig() || len(again.History(0)) != 0 {
			t.Fatal("repeated recovery")
		}
	}
}

func TestHistoryRoundTripIsolationAndLog(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir)
	cfg := s.Config()
	cfg.Logging = false
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	first := sampleResult(1)
	if err := s.Record(first); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "clean.jsonl")
	if _, err := os.Stat(logPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled log: %v", err)
	}
	cfg.Logging = true
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	second := sampleResult(2)
	if err := s.Record(second); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var logged CleanResult
	if err := json.Unmarshal(log, &logged); err != nil || !reflect.DeepEqual(logged, second) {
		t.Fatalf("log mismatch: %v, %s", err, log)
	}
	second.Items[0].Status = "caller mutation"
	short := s.History(1)
	if len(short) != 1 || short[0].Items[0].Status != "success" {
		t.Fatalf("snapshot mismatch: %+v", short)
	}
	short[0].Items[0].Status = "reader mutation"
	want := []CleanResult{sampleResult(2), sampleResult(1)}
	for _, all := range [][]CleanResult{s.History(0), openTestStore(t, dir).History(-1)} {
		if !reflect.DeepEqual(all, want) {
			t.Fatalf("history = %+v", all)
		}
	}
}

func TestRecordFailureDoesNotPublishPartialHistory(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir)
	// A directory at the destination makes replacement fail even as admin.
	if err := os.Mkdir(filepath.Join(dir, "history.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(sampleResult(1)); err == nil || len(s.History(0)) != 0 {
		t.Fatalf("failed commit became visible: %v", err)
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".memclean-*.tmp"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("orphaned temp files: %v %v", leftovers, err)
	}
}

func TestLogFailureReportsCommittedHistory(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir)
	cfg := s.Config()
	cfg.Logging = true
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "clean.jsonl"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(sampleResult(1)); !errors.Is(err, ErrLogWrite) {
		t.Fatalf("log error = %v", err)
	}
	if got := openTestStore(t, dir).History(1); len(got) != 1 || got[0].FreedBytes != 1 {
		t.Fatal("expected committed history")
	}
}

func TestConcurrentRecordsAtHistoryLimit(t *testing.T) {
	dir := t.TempDir()
	s := openTestStore(t, dir)
	for i := HistoryLimit; i > 0; i-- {
		s.history = append(s.history, sampleResult(i))
	}
	var wg sync.WaitGroup
	for i := 1; i <= 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := s.Record(sampleResult(HistoryLimit + i)); err != nil {
				t.Errorf("record: %v", err)
			}
			_ = s.History(2)
			_ = s.Config()
		}(i)
	}
	wg.Wait()
	got := openTestStore(t, dir).History(0)
	if len(got) != HistoryLimit || got[len(got)-1].FreedBytes != 9 {
		t.Fatal("incorrect retention window")
	}
	markers := map[uint64]bool{}
	for _, r := range got[:8] {
		markers[r.FreedBytes] = true
	}
	for i := 1; i <= 8; i++ {
		if !markers[uint64(HistoryLimit+i)] {
			t.Fatalf("missing concurrent record %d", i)
		}
	}
}
