package ui

import (
	"sync"
	"time"
)

// StoreState is an immutable snapshot of all UI-observable application state.
type StoreState struct {
	Snapshot              MemorySnapshot
	Settings              Settings
	Privilege             PrivilegeStatus
	AutoStatus            AutoCleanStatus
	RecoveryNotices       []RecoveryNotice
	RecoveryDismissed     bool
	TopProcesses          []ProcessMemory
	TopProcessesLoading   bool
	TopProcessesError     string
	StartupLoadState      StartupLoadState
	StartupLoadErr        string
	StartupTaskMismatch   bool
	StartupMismatchBanner bool
	LastClean             *CleanResult
	LastCleanKey          int64
	Logs                  []CleanLogEntry
	Cleaning              bool
	LastError             string
	HotkeyStatus          string
	HotkeyRegistered      bool
	HotkeyError           string
	LastAutoClean    time.Time
	ThresholdArmed   bool
}

// Store holds thread-safe application state and notifies listeners on mutations.
type Store struct {
	mu        sync.RWMutex
	state     StoreState
	listeners map[int]func(StoreState)
	nextID    int
}

// NewStore initializes a Store with default settings and armed threshold trigger.
func NewStore(initial Settings) *Store {
	return &Store{
		state: StoreState{
			Settings:       initial,
			ThresholdArmed: true,
		},
		listeners: make(map[int]func(StoreState)),
	}
}

// Subscribe registers a state change callback and returns an unsubscribe func.
func (s *Store) Subscribe(fn func(StoreState)) func() {
	s.mu.Lock()
	id := s.nextID
	s.nextID++
	s.listeners[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

// State returns a shallow-safe copy of the current StoreState.
func (s *Store) State() StoreState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cloneLocked()
}

func (s *Store) cloneLocked() StoreState {
	cp := s.state
	if s.state.LastClean != nil {
		res := *s.state.LastClean
		cp.LastClean = &res
	}
	if len(s.state.Logs) > 0 {
		cp.Logs = make([]CleanLogEntry, len(s.state.Logs))
		copy(cp.Logs, s.state.Logs)
	}
	if len(s.state.RecoveryNotices) > 0 {
		cp.RecoveryNotices = make([]RecoveryNotice, len(s.state.RecoveryNotices))
		copy(cp.RecoveryNotices, s.state.RecoveryNotices)
	}
	if len(s.state.TopProcesses) > 0 {
		cp.TopProcesses = make([]ProcessMemory, len(s.state.TopProcesses))
		copy(cp.TopProcesses, s.state.TopProcesses)
	}
	if len(s.state.Privilege.MissingPrivileges) > 0 {
		cp.Privilege.MissingPrivileges = append([]string(nil), s.state.Privilege.MissingPrivileges...)
	}
	return cp
}

// Update mutates the store atomically and notifies subscribers outside the lock.
func (s *Store) Update(fn func(*StoreState)) StoreState {
	s.mu.Lock()
	fn(&s.state)
	snap := s.cloneLocked()
	cbs := make([]func(StoreState), 0, len(s.listeners))
	for _, cb := range s.listeners {
		cbs = append(cbs, cb)
	}
	s.mu.Unlock()

	for _, cb := range cbs {
		cb(snap)
	}
	return snap
}

// EvaluateAutoClean evaluates whether local threshold or interval auto-cleaning
// should fire right now (used when backend ExternalScheduler is not enabled).
// Uses a 5-point hysteresis dead-band below threshold to prevent repeated thrashing.
func (s *Store) EvaluateAutoClean(now time.Time) (CleanSource, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	auto := s.state.Settings.Auto
	if s.state.Cleaning || (!auto.ThresholdEnabled && !auto.IntervalEnabled) {
		return "", false
	}

	usedPct := s.state.Snapshot.Physical.Percent
	threshold := float64(auto.ThresholdPercent)
	if !s.state.ThresholdArmed && (usedPct <= threshold-5.0 || usedPct == 0) {
		s.state.ThresholdArmed = true
	}

	cooldown := time.Duration(auto.CooldownSeconds) * time.Second
	if cooldown <= 0 {
		cooldown = 60 * time.Second
	}
	if !s.state.LastAutoClean.IsZero() && now.Sub(s.state.LastAutoClean) < cooldown {
		return "", false
	}

	interval := time.Duration(auto.IntervalMinutes) * time.Minute
	if auto.IntervalEnabled && interval > 0 {
		if s.state.LastAutoClean.IsZero() {
			s.state.LastAutoClean = now
		} else if now.Sub(s.state.LastAutoClean) >= interval {
			s.state.LastAutoClean = now
			return CleanSourceInterval, true
		}
	}

	if auto.ThresholdEnabled && s.state.ThresholdArmed && usedPct >= threshold {
		s.state.ThresholdArmed = false
		s.state.LastAutoClean = now
		return CleanSourceThreshold, true
	}

	return "", false
}
