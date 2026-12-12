package store

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"memclean/internal/backend/memory"
)

const (
	configFile  = "config.json"
	historyFile = "history.json"
)

// RecoveryNotice describes this Open only. An empty BackupPath means the
// original remains in place and writes to this file are disabled.
type RecoveryNotice struct {
	File       string `json:"file"`
	BackupPath string `json:"backupPath"`
	Warning    string `json:"warning,omitempty"`
}

func (s *Store) DataDir() string { return s.dir }

func (s *Store) RecoveryNotices() []RecoveryNotice { return slices.Clone(s.notices) }

// Decode into a fresh value. Never return a partially decoded configuration
// or history, or treat a sharing violation as evidence of corruption.
func loadFile[T any](s *Store, name string, fallback T, validate func(*T) error) (T, error) {
	path := filepath.Join(s.dir, name)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if name == configFile {
			return fallback, writeJSON(path, fallback)
		}
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	var value T
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&value); err == nil {
		if _, tail := d.Token(); tail != io.EOF {
			err = errors.New("unexpected trailing data")
		} else {
			err = validate(&value)
		}
	}
	if err == nil {
		return value, nil
	}

	// Rename next to the original before creating a fresh file. Never rename
	// directories, junctions or symlinks to try to repair their targets.
	backup := path + ".corrupt-" + time.Now().UTC().Format("20060102T150405.000000000Z") + "-" + rand.Text() + ".bak"
	notice := RecoveryNotice{File: name}
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			err = fmt.Errorf("%s is not a regular file", path)
		} else {
			err = os.Rename(path, backup)
		}
	}
	if err != nil {
		if s.blocked == nil {
			s.blocked = make(map[string]error)
		}
		s.blocked[name] = fmt.Errorf("cannot isolate %s: %w", name, err)
		notice.Warning = s.blocked[name].Error()
	} else {
		notice.BackupPath = backup
		if err := writeJSON(path, fallback); err != nil {
			notice.Warning = err.Error()
		}
	}
	s.notices = append(s.notices, notice)
	return fallback, nil
}

func validateHistory(records *[]CleanResult) error {
	if *records == nil || len(*records) > HistoryLimit {
		return fmt.Errorf("expected an array of at most %d entries", HistoryLimit)
	}
	for i := range *records {
		r := &(*records)[i]
		if err := r.validate(); err != nil {
			return err
		}
		// Older samples stored current and peak in SystemCache and also
		// derived a misleading available value. Migrate in memory only.
		for _, sample := range []*memory.Stats{&r.Before, &r.After} {
			ws := sample.SystemWorkingSet
			if ws == (memory.WorkingSetStats{}) {
				ws.CurrentBytes, ws.PeakBytes = sample.SystemCache.Used, sample.SystemCache.Total
			}
			sample.SetSystemWorkingSet(ws.CurrentBytes, ws.PeakBytes)
		}
	}
	return nil
}
