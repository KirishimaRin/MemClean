package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func loggingStore(t *testing.T) (*Store, string) {
	t.Helper()
	s := openTestStore(t, t.TempDir())
	c := s.Config()
	c.Logging = true
	if err := s.UpdateConfig(c); err != nil {
		t.Fatal(err)
	}
	return s, filepath.Join(s.DataDir(), logFile)
}

func TestRotateAndClearHistory(t *testing.T) {
	s, path := loggingStore(t)
	line, err := json.Marshal(sampleResult(1))
	if err != nil {
		t.Fatal(err)
	}
	exact := append(bytes.Repeat([]byte{' '}, LogMaxBytes-len(line)-1), line...)
	exact = append(exact, '\n')
	// First add a record that exactly fills the active file.
	putFile(t, path, exact[:LogMaxBytes-len(line)-1])
	if err := s.Record(sampleResult(1)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fileBytes(t, path), exact) {
		t.Fatal("premature rotation")
	}
	if err := s.Record(sampleResult(2)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fileBytes(t, path+".1"), exact) {
		t.Fatal("previous generation truncated")
	}
	var r CleanResult
	if err := json.Unmarshal(fileBytes(t, path), &r); err != nil || r.FreedBytes != 2 {
		t.Fatalf("rotation lost next record: %v", err)
	}
	exact[0] = '\t'
	putFile(t, path, exact)
	if err := s.Record(sampleResult(3)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fileBytes(t, path+".1"), exact) {
		t.Fatal("stale rotated file")
	}
	if _, err := os.Stat(path + ".2"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unbounded generations")
	}
	cfg := s.Config()
	cfg.Logging = false
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.ClearHistory(); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.History(0)) != 0 || len(openTestStore(t, s.DataDir()).History(0)) != 0 {
		t.Fatal("clear not durable")
	}
	for _, p := range []string{path, path + ".1"} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("log retained: %v", err)
		}
	}
}

func TestLegacyLogBoundAndOversizedRecord(t *testing.T) {
	s, path := loggingStore(t)
	putFile(t, path, append(bytes.Repeat([]byte{'x'}, 2*LogMaxBytes), []byte("\n{}\npartial")...))
	if err := s.Record(sampleResult(9)); err != nil {
		t.Fatal(err)
	}
	if got := string(fileBytes(t, path+".1")); got != "{}\n" {
		t.Fatalf("tail length %d", len(got))
	}
	large := sampleResult(10)
	large.AfterError = strings.Repeat("x", LogMaxBytes)
	before := fileBytes(t, path)
	if err := s.Record(large); !errors.Is(err, ErrLogWrite) || s.History(1)[0].FreedBytes != 10 || !bytes.Equal(before, fileBytes(t, path)) {
		t.Fatalf("oversized record: %v", err)
	}
}

func TestClearHistoryFailures(t *testing.T) {
	s, path := loggingStore(t)
	if err := s.Record(sampleResult(1)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".1", 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearHistory(); !errors.Is(err, ErrLogClear) || len(s.History(0)) != 0 {
		t.Fatalf("partial clear: %v", err)
	}
	if info, err := os.Stat(path + ".1"); err != nil || !info.IsDir() {
		t.Fatal("deleted directory in place of log")
	}
	if err := s.Record(sampleResult(2)); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(s.DataDir(), historyFile)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearHistory(); err == nil || errors.Is(err, ErrLogClear) || len(s.History(0)) != 1 || len(fileBytes(t, path)) == 0 {
		t.Fatalf("failed history commit: %v", err)
	}
}

func TestConcurrentClearAndRecord(t *testing.T) {
	s, path := loggingStore(t)
	var wg sync.WaitGroup
	for i := 1; i <= 8; i++ {
		wg.Go(func() {
			if err := s.Record(sampleResult(i)); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := s.ClearHistory(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	count := len(s.History(0))
	log, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(openTestStore(t, s.DataDir()).History(0)) != count || bytes.Count(log, []byte{'\n'}) != count {
		t.Fatal("inconsistent history and log")
	}
}
