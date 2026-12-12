// Package service exposes the Windows backend to native Go clients and MyGo IPC.
package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/scheduler"
	"memclean/internal/backend/store"
	"memclean/internal/backend/system"
)

var (
	ErrClosed          = errors.New("MemClean backend closed")
	ErrAlreadyElevated = errors.New("MemClean is already elevated")
)

// BackendService is constructed with Open. Bind this value before mygo.App.Run.
type BackendService struct {
	store    *store.Store
	dataDir  string // absolute only for an explicit -data-dir
	engine   *scheduler.Engine
	sample   func() (memory.Stats, error)
	apply    func(memory.Region) error
	elevated func() (bool, error)

	ctx      context.Context
	cancel   context.CancelFunc
	shutdown sync.Once
	life     sync.RWMutex
	configMu sync.Mutex
	cleanMu  sync.Mutex
	taskSlot chan struct{}
	startup  startupState
	events   eventHub
}

// Open loads local state and starts the configured scheduler.
func Open(dir string) (*BackendService, error) {
	return openWith(dir, memory.Snapshot, func(r memory.Region) error {
		return system.WithPrivileges(memory.Privileges(r), func() error { return memory.CleanRegion(r) })
	})
}

func openWith(dir string, sample func() (memory.Stats, error), apply func(memory.Region) error) (*BackendService, error) {
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		dir = abs
	}
	data, err := store.Open(dir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &BackendService{store: data, dataDir: dir, ctx: ctx, cancel: cancel, sample: sample, apply: apply,
		taskSlot: make(chan struct{}, 1), elevated: system.IsElevated,
		startup: startupState{read: system.ReadStartup, configure: system.ConfigureStartup}}
	s.engine = scheduler.NewWithHooks(data.Config(), sample, func(trigger string, regions memory.Region) error {
		report, err := s.clean(ctx, regions, trigger)
		if err != nil {
			return err
		}
		switch report.Outcome {
		case OutcomeSucceeded, OutcomePartial:
			return nil
		case OutcomeDenied:
			return scheduler.ErrDenied
		default:
			return scheduler.ErrFailed
		}
	}, func(err error) {
		if ctx.Err() == nil {
			s.events.publish(Event{Kind: "error", Error: err.Error()})
		}
	}, scheduler.Hooks{
		Suppress: system.SuppressAutoClean,
		Changed: func(reason string) {
			s.events.publish(Event{Kind: "auto_status", AutoReason: reason})
		},
	})
	return s, nil
}

// AcquireInstance claims this user's interactive session. The host owns the handle.
func AcquireInstance() (*system.Instance, error) { return system.AcquireInstance() }

// Close stops scheduling, waits for in-flight operations, and ends subscriptions.
// Host lifecycle functions are deliberately outside the set of remotely callable methods.
func Close(s *BackendService) {
	s.shutdown.Do(func() {
		s.cancel()
		s.engine.Close()
		s.life.Lock()
		defer s.life.Unlock()
		s.events.close()
	})
}

// enter holds a read lock until the operation completes, unless shutdown started.
func (s *BackendService) enter() bool {
	s.life.RLock()
	if s.ctx.Err() != nil {
		s.life.RUnlock()
		return false
	}
	return true
}

func (s *BackendService) Snapshot() (memory.Stats, error) {
	if !s.enter() {
		return memory.Stats{}, ErrClosed
	}
	defer s.life.RUnlock()
	return s.sample()
}

// TopProcesses is a one-shot query. Neither Open nor Snapshot enumerates processes.
func (s *BackendService) TopProcesses(ctx context.Context, limit int) ([]memory.ProcessMemory, error) {
	if !s.enter() {
		return nil, ErrClosed
	}
	defer s.life.RUnlock()
	return memory.TopProcesses(ctx, limit)
}

// DataDir also resolves the implicit default. Keep dataDir unchanged so that
// elevation still distinguishes a custom directory from the default.
func (s *BackendService) DataDir() string { return s.store.DataDir() }

func (s *BackendService) RecoveryNotices() []store.RecoveryNotice {
	return s.store.RecoveryNotices()
}

func (s *BackendService) Config() store.Config { return s.store.Config() }

func (s *BackendService) PauseAutoClean(minutes int) error {
	if !s.enter() {
		return ErrClosed
	}
	defer s.life.RUnlock()
	return s.engine.PauseAutoClean(minutes)
}

func (s *BackendService) ResumeAutoClean() error {
	if !s.enter() {
		return ErrClosed
	}
	defer s.life.RUnlock()
	s.engine.ResumeAutoClean()
	return nil
}

func (s *BackendService) AutoCleanStatus() scheduler.AutoCleanStatus {
	return s.engine.AutoCleanStatus()
}

func (s *BackendService) UpdateConfig(config store.Config) error {
	if !s.enter() {
		return ErrClosed
	}
	defer s.life.RUnlock()
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if err := s.store.UpdateConfig(config); err != nil {
		return err
	}
	s.engine.Update(config)
	s.events.publish(Event{Kind: "config"})
	return nil
}

func (s *BackendService) History(limit int) []store.CleanResult {
	history := s.store.History(limit)
	for _, result := range history {
		for i, item := range result.Items {
			if item.Status == "denied" && item.Error != ReasonAdminRequired && item.Error != ReasonPrivilegeNotHeld {
				// Old entries may contain localized OS messages. Their original
				// token state is unknown, so never infer that elevation is needed.
				result.Items[i].Error = ReasonAccessDenied
			}
		}
	}
	return history
}

// ClearHistory serializes the history commit and event with clean reports.
func (s *BackendService) ClearHistory() error {
	if !s.enter() {
		return ErrClosed
	}
	defer s.life.RUnlock()
	if !s.cleanMu.TryLock() {
		return scheduler.ErrBusy
	}
	defer s.cleanMu.Unlock()
	err := s.store.ClearHistory()
	if err == nil || errors.Is(err, store.ErrLogClear) {
		s.events.publish(Event{Kind: "history_cleared"})
	}
	return err
}

func (s *BackendService) IsElevated() (bool, error) {
	if !s.enter() {
		return false, ErrClosed
	}
	defer s.life.RUnlock()
	return s.elevated()
}

// RequestElevation is the native host's restart entry point. A nil result
// means the host should shut down. Every error leaves the service intact.
func RequestElevation(ctx context.Context, s *BackendService) error {
	elevated, err := s.IsElevated()
	if err != nil {
		return err
	}
	if elevated {
		return ErrAlreadyElevated
	}
	if s.dataDir != "" {
		// Registered tasks cannot preserve a non-default directory.
		return launchElevated(ctx, nil, s.RelaunchElevated)
	}
	return launchElevated(ctx, s.RunScheduled, s.RelaunchElevated)
}

func launchElevated(ctx context.Context, scheduled func(context.Context) error, runas func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var taskErr error
	if scheduled != nil {
		taskErr = scheduled(ctx)
		if taskErr == nil {
			return nil
		}
		// The Scheduler has its own deadline. Only cancellation of the
		// original request should prevent the interactive fallback.
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	err := runas()
	if err != nil && taskErr != nil && !errors.Is(taskErr, system.ErrTaskNotConfigured) {
		return errors.Join(taskErr, err)
	}
	return err
}

func (s *BackendService) RelaunchElevated() error {
	if !s.enter() {
		return ErrClosed
	}
	defer s.life.RUnlock()
	return system.RelaunchElevated(s.relaunchArgs()...)
}

// Only host-owned values cross the elevation boundary. In particular, the IPC
// method accepts no arbitrary command line or caller-selected executable.
func (s *BackendService) relaunchArgs() []string {
	args := []string{"-wait-pid", strconv.Itoa(os.Getpid())}
	if s.dataDir != "" {
		args = append(args, "-data-dir", s.dataDir)
	}
	return args
}

// Include queueing behind another Scheduler call in the caller's timeout.
func (s *BackendService) enterTask(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.enter() {
		return ErrClosed
	}
	select {
	case s.taskSlot <- struct{}{}:
		return nil
	case <-ctx.Done():
		s.life.RUnlock()
		return ctx.Err()
	case <-s.ctx.Done():
		s.life.RUnlock()
		return ErrClosed
	}
}

func (s *BackendService) leaveTask() {
	<-s.taskSlot
	s.life.RUnlock()
}

// RunScheduled always lets system.RunScheduled verify the live task before launch.
func (s *BackendService) RunScheduled(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.enterTask(ctx); err != nil {
		return err
	}
	defer s.leaveTask()
	if s.dataDir != "" {
		return errors.New("scheduled launch requires the default data directory")
	}
	return system.RunScheduled(ctx)
}
