package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"memclean/internal/backend/system"
)

const startupTTL = 30 * time.Second

// ErrStartupHintWrite signals a partial commit. Windows already has the new
// task definition, so callers should refresh rather than blindly rolling back.
var ErrStartupHintWrite = errors.New("task saved but the local startup preference could not be saved")

// startupState belongs to one service. Its mutex is never held while waiting
// for the Task Scheduler slot or running PowerShell.
type startupState struct {
	read      func(context.Context) (system.StartupOptions, error)
	configure func(context.Context, bool, bool) error

	mu         sync.Mutex
	generation uint64
	options    system.StartupOptions
	expires    time.Time
	pending    *startupRead
}

type startupRead struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	options system.StartupOptions // immutable after done closes
	err     error
}

// ReadStartup shares a pending query and reuses successful results for 30 seconds.
func (s *BackendService) ReadStartup(ctx context.Context) (system.StartupOptions, error) {
	return s.readStartup(ctx, false)
}

// RefreshStartup bypasses a cached result, joining a live query if one exists.
func (s *BackendService) RefreshStartup(ctx context.Context) (system.StartupOptions, error) {
	return s.readStartup(ctx, true)
}

func (s *BackendService) readStartup(ctx context.Context, refresh bool) (system.StartupOptions, error) {
	if err := ctx.Err(); err != nil {
		return system.StartupOptions{}, err
	}
	c := &s.startup
	c.mu.Lock()
	if s.ctx.Err() != nil {
		c.mu.Unlock()
		return system.StartupOptions{}, ErrClosed
	}
	if !refresh && time.Now().Before(c.expires) {
		options := c.options
		c.mu.Unlock()
		return options, nil
	}
	if c.pending == nil {
		// The first caller's deadline must not cancel another caller's read.
		shared, cancel := context.WithCancel(s.ctx)
		c.pending = &startupRead{done: make(chan struct{}), cancel: cancel}
		c.expires = time.Time{}
		go s.queryStartup(shared, c.generation)
	}
	q := c.pending
	q.waiters++
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		c.mu.Lock()
		q.waiters--
		if q.waiters == 0 && c.pending == q {
			c.finishLocked(system.StartupOptions{}, ctx.Err())
		}
		c.mu.Unlock()
		return system.StartupOptions{}, ctx.Err()
	case <-s.ctx.Done():
		return system.StartupOptions{}, ErrClosed
	case <-q.done:
		return q.options, q.err
	}
}

func (s *BackendService) queryStartup(ctx context.Context, generation uint64) {
	var options system.StartupOptions
	err := s.enterTask(ctx)
	if err == nil {
		defer s.leaveTask()
		// A write may have satisfied this read while it waited for the slot.
		if err = ctx.Err(); err == nil {
			options, err = s.startup.read(ctx)
		}
	}
	c := &s.startup
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation != c.generation {
		return
	}
	if s.ctx.Err() != nil {
		options, err = system.StartupOptions{}, ErrClosed
	}
	c.finishLocked(options, err)
}

// finishLocked retires the current generation, including any worker still
// queued or returning after cancellation. Only successful results are cached.
func (c *startupState) finishLocked(options system.StartupOptions, err error) {
	c.generation++
	if err == nil {
		c.options, c.expires = options, time.Now().Add(startupTTL)
	}
	if q := c.pending; q != nil {
		c.pending = nil
		q.cancel()
		q.options, q.err = options, err
		close(q.done)
	}
}

// ConfigureStartup publishes the committed settings before releasing the slot.
func (s *BackendService) ConfigureStartup(ctx context.Context, options system.StartupOptions) error {
	if err := s.enterTask(ctx); err != nil {
		return err
	}
	defer s.leaveTask()
	c := &s.startup
	if err := c.configure(ctx, options.AutoStart, options.SkipUAC); err != nil {
		return err
	}
	hintErr := s.store.SetSkipUACHint(options.SkipUAC)
	c.mu.Lock()
	c.finishLocked(options, nil)
	c.mu.Unlock()
	if hintErr != nil {
		return errors.Join(ErrStartupHintWrite, hintErr)
	}
	return nil
}
