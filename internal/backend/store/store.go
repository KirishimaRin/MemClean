// Package store owns a single MemClean instance's configuration and recent history.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"memclean/internal/backend/memory"
)

const HistoryLimit = 256

// ErrLogWrite indicates Record committed the history but could not append its
// optional JSON-lines log. Do not retry the cleanup or the history write.
var ErrLogWrite = errors.New("history committed, log write failed")

type RegionResult struct {
	Region   memory.Region `json:"region"`
	Status   string        `json:"status"`
	Error    string        `json:"error,omitempty"`
	Duration time.Duration `json:"duration"`
}

type CleanResult struct {
	StartedAt   time.Time      `json:"startedAt"`
	Trigger     string         `json:"trigger"`
	Regions     memory.Region  `json:"regions"`
	Before      memory.Stats   `json:"before"`
	After       memory.Stats   `json:"after"`
	BeforeError string         `json:"beforeError,omitempty"`
	AfterError  string         `json:"afterError,omitempty"`
	FreedBytes  uint64         `json:"freedBytes"`
	Duration    time.Duration  `json:"duration"`
	Items       []RegionResult `json:"items"`
}

func (r CleanResult) clone() CleanResult {
	r.Items = slices.Clone(r.Items)
	return r
}

func (r CleanResult) validate() error {
	if r.StartedAt.IsZero() || r.Regions == 0 || r.Regions&^memory.All != 0 {
		return errors.New("cleanup result requires a start time and valid region mask")
	}
	var seen memory.Region
	for _, item := range r.Items {
		if item.Region == 0 || item.Region&(item.Region-1) != 0 || r.Regions&item.Region == 0 || seen&item.Region != 0 || item.Status == "" {
			return fmt.Errorf("invalid or duplicate region result for %#x", item.Region)
		}
		seen |= item.Region
	}
	return nil
}

type Store struct {
	mu      sync.RWMutex
	dir     string
	config  Config
	history []CleanResult    // newest first
	notices []RecoveryNotice // fixed at Open
	blocked map[string]error // never overwrite a file that could not be isolated
}

// DefaultDir resolves the application data location without opening a store,
// creating files, loading history, or starting the scheduling engine.
func DefaultDir() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		var err error
		if base, err = os.UserConfigDir(); err != nil {
			return "", err
		}
	}
	return filepath.Abs(filepath.Join(base, "MemClean"))
}

// Open reads existing files. Missing config keys inherit defaults for migration.
// Invalid contents are isolated independently. See RecoveryNotices.
// Use one Store per directory and acquire the application's single-instance
// guard before opening the production store.
func Open(dir string) (*Store, error) {
	if dir == "" {
		var err error
		if dir, err = DefaultDir(); err != nil {
			return nil, err
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir}
	settings, err := loadFile(s, configFile, diskConfig{Config: DefaultConfig()}, func(d *diskConfig) error {
		return d.Validate()
	})
	if err != nil {
		return nil, err
	}
	s.config = settings.Config
	s.history, err = loadFile(s, historyFile, []CleanResult{}, validateHistory)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func writeJSON(path string, value any) error {
	return writeAtomic(path, func(f *os.File) error {
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		return enc.Encode(value)
	})
}

func writeAtomic(path string, write func(*os.File) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".memclean-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return os.Rename(f.Name(), path)
}

func (s *Store) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config
}

func (s *Store) UpdateConfig(c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.blocked[configFile]; err != nil {
		return err
	}
	path := filepath.Join(s.dir, configFile)
	// Back up the last validated state, never unverified bytes from disk.
	if err := writeJSON(path+".bak", s.config); err != nil {
		return fmt.Errorf("backup config: %w", err)
	}
	if err := writeJSON(path, c); err != nil {
		return err
	}
	s.config = c
	return nil
}

func (s *Store) Record(result CleanResult) error {
	if err := result.validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.blocked[historyFile]; err != nil {
		return err
	}
	next := make([]CleanResult, 1, min(len(s.history)+1, HistoryLimit))
	next[0] = result.clone()
	next = append(next, s.history[:min(len(s.history), HistoryLimit-1)]...)
	if err := writeJSON(filepath.Join(s.dir, historyFile), next); err != nil {
		return err
	}
	s.history = next
	if !s.config.Logging {
		return nil
	}
	if err := appendLog(filepath.Join(s.dir, logFile), next[0]); err != nil {
		return fmt.Errorf("%w: %w", ErrLogWrite, err)
	}
	return nil
}

// History returns an independent newest-first snapshot. A nonpositive limit
// selects all retained entries.
func (s *Store) History(limit int) []CleanResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > len(s.history) {
		limit = len(s.history)
	}
	out := make([]CleanResult, limit)
	for i := range out {
		out[i] = s.history[i].clone()
	}
	return out
}
