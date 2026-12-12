package scheduler

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/store"
)

// A virtual clock orders deadlines but does not synchronize reads in the
// test with future writes in the worker. Protect all callback observations.
type reasonLog struct {
	mu      sync.Mutex
	reasons []string
}

func (log *reasonLog) record(reason string) {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.reasons = append(log.reasons, reason)
}

func (log *reasonLog) snapshot() []string {
	log.mu.Lock()
	defer log.mu.Unlock()
	return slices.Clone(log.reasons)
}

func TestPermissionBackoffAndManualRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.ThresholdEnabled = true
		cfg.Auto.CooldownSeconds = 3
		var samples, attempts atomic.Int32
		var events reasonLog
		e := NewWithHooks(cfg, func() (memory.Stats, error) {
			samples.Add(1)
			return memory.Stats{Physical: memory.Usage{Percent: 97}}, nil
		}, func(string, memory.Region) error {
			attempts.Add(1)
			switch attempts.Load() {
			case 1, 2, 4, 5:
				return ErrDenied
			case 3:
				return ErrFailed
			default:
				return nil
			}
		}, func(err error) { t.Errorf("duplicate diagnostic: %v", err) }, Hooks{Changed: events.record})
		defer e.Close()
		advance(4 * time.Second)
		if attempts.Load() != 2 || !e.AutoCleanStatus().PermissionPaused || !slices.Equal(events.snapshot(), []string{"permission_denied"}) {
			t.Fatalf("attempts=%d status=%+v events=%v", attempts.Load(), e.AutoCleanStatus(), events.snapshot())
		}
		before := samples.Load()
		advance(time.Hour)
		if samples.Load() != before || attempts.Load() != 2 || len(events.snapshot()) != 1 {
			t.Fatalf("polling during permission block: %d %d %v", samples.Load(), attempts.Load(), events.snapshot())
		}
		e.Cleaned()
		advance(2 * time.Second)
		if attempts.Load() != 2 || e.AutoCleanStatus().PermissionPaused {
			t.Fatal("manual cooldown or unblock")
		}
		advance(7 * time.Second)
		if attempts.Load() != 5 || !e.AutoCleanStatus().PermissionPaused {
			t.Fatalf("failure latched threshold: %d attempts", attempts.Load())
		}
		cfg.Regions = memory.StandbyList
		e.Update(cfg)
		advance(time.Minute)
		if attempts.Load() != 6 || e.AutoCleanStatus().PermissionPaused || !slices.Equal(events.snapshot(), []string{"permission_denied", "manual_clean", "permission_denied", "config_updated"}) {
			t.Fatalf("post-update latch: %d %v", attempts.Load(), events.snapshot())
		}
	})
}

func TestFullscreenProbedOnlyAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		var probes, cleans atomic.Int32
		var events reasonLog
		e := NewWithHooks(cfg, nil, func(string, memory.Region) error { cleans.Add(1); return nil }, nil, Hooks{
			Suppress: func() (bool, error) { probes.Add(1); return probes.Load() < 3, nil },
			Changed:  events.record,
		})
		defer e.Close()
		advance(3 * time.Hour)
		cfg.Auto.IntervalEnabled = true
		cfg.Auto.IntervalMinutes = 1
		e.Update(cfg)
		advance(59 * time.Second)
		if probes.Load() != 0 {
			t.Fatal("idle probe")
		}
		advance(61 * time.Second)
		if probes.Load() != 2 || cleans.Load() != 0 || !e.AutoCleanStatus().FullscreenSuppressed || !slices.Equal(events.snapshot(), []string{"fullscreen"}) {
			t.Fatalf("suppression: %d %d %v", probes.Load(), cleans.Load(), events.snapshot())
		}
		advance(time.Minute)
		if probes.Load() != 3 || cleans.Load() != 1 || e.AutoCleanStatus().FullscreenSuppressed || !slices.Equal(events.snapshot(), []string{"fullscreen", "fullscreen_cleared"}) {
			t.Fatalf("resume: %d %d %v", probes.Load(), cleans.Load(), events.snapshot())
		}
		cfg.Auto.PauseOnFullscreen = false
		e.Update(cfg)
		advance(time.Minute)
		if probes.Load() != 3 || cleans.Load() != 2 {
			t.Fatal("disabled check still called")
		}
	})
}

func TestPauseAndThresholdSuppression(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.ThresholdEnabled = true
		cfg.Auto.CooldownSeconds = 1
		var samples, probes, cleans atomic.Int32
		var events reasonLog
		e := NewWithHooks(cfg, func() (memory.Stats, error) {
			samples.Add(1)
			return memory.Stats{Physical: memory.Usage{Percent: 96}}, nil
		}, func(string, memory.Region) error { cleans.Add(1); return nil }, nil, Hooks{
			Suppress: func() (bool, error) { probes.Add(1); return probes.Load() == 1, nil },
			Changed:  events.record,
		})
		defer e.Close()
		for _, m := range []int{-1, 0, 1441} {
			if e.PauseAutoClean(m) == nil {
				t.Fatalf("accepted %d", m)
			}
		}
		if err := e.PauseAutoClean(1); err != nil {
			t.Fatal(err)
		}
		if !e.AutoCleanStatus().PausedUntil.Equal(time.Now().Add(time.Minute)) {
			t.Fatal("wrong expiry")
		}
		e.Cleaned()
		advance(59 * time.Second)
		if samples.Load() != 0 || probes.Load() != 0 || cleans.Load() != 0 {
			t.Fatal("work during timed pause")
		}
		advance(30 * time.Second)
		if !e.AutoCleanStatus().PausedUntil.IsZero() || probes.Load() != 1 || cleans.Load() != 0 {
			t.Fatalf("expiry/backoff: %v %d %d", events.snapshot(), probes.Load(), cleans.Load())
		}
		advance(time.Second)
		if probes.Load() != 2 || cleans.Load() != 1 {
			t.Fatalf("threshold failed to recheck: %d %d", probes.Load(), cleans.Load())
		}
		if err := e.PauseAutoClean(5); err != nil {
			t.Fatal(err)
		}
		e.ResumeAutoClean()
		e.ResumeAutoClean()
		if !slices.Equal(events.snapshot(), []string{"paused", "expired", "fullscreen", "fullscreen_cleared", "paused", "resumed"}) {
			t.Fatalf("%v", events.snapshot())
		}
	})
}

func TestPauseWinsDuringFullscreenProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.IntervalEnabled = true
		cfg.Auto.IntervalMinutes = 1
		release := make(chan struct{})
		var probes, cleans, diagnostics atomic.Int32
		e := NewWithHooks(cfg, nil, func(string, memory.Region) error { cleans.Add(1); return nil }, func(error) { diagnostics.Add(1) }, Hooks{
			Suppress: func() (bool, error) { probes.Add(1); <-release; return false, errors.New("shell unavailable") },
		})
		defer e.Close()
		advance(time.Minute)
		if err := e.PauseAutoClean(1); err != nil {
			t.Fatal(err)
		}
		close(release)
		synctest.Wait()
		if probes.Load() != 1 || cleans.Load() != 0 || diagnostics.Load() != 0 {
			t.Fatal("stale decision applied")
		}
		advance(2 * time.Minute)
		if probes.Load() != 3 || cleans.Load() != 2 || diagnostics.Load() != 1 {
			t.Fatalf("probe failure policy: %d %d %d", probes.Load(), cleans.Load(), diagnostics.Load())
		}
	})
}

func TestUpdateDuringBatchPreservesCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.ThresholdEnabled = true
		cfg.Auto.CooldownSeconds = 10
		var attempts atomic.Int32
		release := make(chan struct{})
		e := New(cfg, func() (memory.Stats, error) {
			return memory.Stats{Physical: memory.Usage{Percent: 96}}, nil
		}, func(string, memory.Region) error {
			attempts.Add(1)
			<-release
			return ErrDenied
		}, nil)
		defer e.Close()
		advance(time.Second)
		cfg.Regions = memory.StandbyList
		e.Update(cfg)
		close(release)
		synctest.Wait()
		advance(9 * time.Second)
		if attempts.Load() != 1 {
			t.Fatal("settings change bypassed the active batch cooldown")
		}
		advance(time.Second)
		if attempts.Load() != 2 || e.AutoCleanStatus().PermissionPaused {
			t.Fatal("stale denial counted against new settings")
		}
		advance(10 * time.Second)
		if attempts.Load() != 3 || !e.AutoCleanStatus().PermissionPaused {
			t.Fatal("updated settings never paused")
		}
	})
}
