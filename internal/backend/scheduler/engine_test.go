package scheduler

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/store"
)

func advance(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func TestThresholdLatchCooldownAndBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.CooldownSeconds = 5
		var percent atomic.Int64
		percent.Store(80)
		var attempts, samples atomic.Int64
		e := New(cfg, func() (memory.Stats, error) {
			samples.Add(1)
			return memory.Stats{Physical: memory.Usage{Percent: float64(percent.Load())}}, nil
		}, func(trigger string, regions memory.Region) error {
			if trigger != "threshold" || regions != cfg.Regions {
				t.Errorf("unexpected request %s %#x", trigger, regions)
			}
			attempts.Add(1)
			if attempts.Load() == 1 {
				return fmt.Errorf("service: %w", ErrBusy)
			}
			return nil
		}, func(err error) { t.Errorf("busy reported as error: %v", err) })
		defer e.Close()
		advance(time.Minute)
		if samples.Load() != 0 {
			t.Fatal("disabled worker polled memory")
		}
		cfg.Auto.ThresholdEnabled = true
		e.Update(cfg)
		synctest.Wait()
		advance(time.Second)
		if attempts.Load() != 2 {
			t.Fatalf("busy retry: %d attempts", attempts.Load())
		}
		percent.Store(79)
		advance(10 * time.Second)
		percent.Store(81)
		advance(time.Second)
		if attempts.Load() != 2 {
			t.Fatal("threshold jitter rearmed cleanup")
		}
		percent.Store(78)
		advance(time.Second)
		e.Cleaned()
		percent.Store(82)
		advance(4 * time.Second)
		if attempts.Load() != 2 {
			t.Fatal("manual cooldown ignored")
		}
		advance(time.Second)
		if attempts.Load() != 3 {
			t.Fatal("threshold did not fire after cooldown")
		}
	})
}

func TestIntervalDeadlineAndReconfiguration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.IntervalEnabled = true
		cfg.Auto.IntervalMinutes = 1
		cfg.Auto.CooldownSeconds = 75
		var times []time.Time
		base := time.Now()
		e := New(cfg, func() (memory.Stats, error) {
			t.Error("interval-only worker polled memory")
			return memory.Stats{}, nil
		}, func(trigger string, regions memory.Region) error {
			if trigger != "interval" || regions != memory.StandbyList {
				t.Errorf("unexpected request: %s %#x", trigger, regions)
			}
			times = append(times, time.Now())
			return nil
		}, nil)
		defer e.Close()
		advance(45 * time.Second)
		cfg.Regions = memory.StandbyList
		e.Update(cfg)
		advance(15 * time.Second)
		advance(75 * time.Second)
		e.Cleaned()
		advance(10 * time.Second)
		cfg.Auto.IntervalMinutes = 2
		e.Update(cfg)
		advance(2 * time.Minute)
		if len(times) != 3 || times[0].Sub(base) != time.Minute || times[1].Sub(times[0]) != 75*time.Second || times[2].Sub(times[1]) != 130*time.Second {
			t.Fatalf("unexpected deadlines %+v", times)
		}
	})
}

func TestSampleFailureLeavesIntervalActive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.ThresholdEnabled, cfg.Auto.IntervalEnabled = true, true
		cfg.Auto.IntervalMinutes = 1
		badSample := errors.New("sample failed")
		var reports, cleans int
		ready := make(chan struct{})
		var e *Engine
		e = New(cfg, func() (memory.Stats, error) { return memory.Stats{}, badSample }, func(trigger string, _ memory.Region) error {
			<-ready
			cleans++
			if trigger != "interval" {
				t.Errorf("unexpected trigger %s", trigger)
			}
			cfg.Auto.ThresholdEnabled, cfg.Auto.IntervalEnabled = false, false
			e.Update(cfg)
			e.Cleaned()
			return nil
		}, func(err error) {
			reports++
			if !errors.Is(err, badSample) {
				t.Errorf("lost sample error: %v", err)
			}
		})
		defer e.Close()
		close(ready)
		advance(3 * time.Minute)
		if reports != 1 || cleans != 1 {
			t.Fatalf("reports=%d cleans=%d", reports, cleans)
		}
	})
}

func TestUpdateDiscardsInflightSample(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.ThresholdEnabled = true
		release := make(chan struct{})
		e := New(cfg, func() (memory.Stats, error) {
			<-release
			return memory.Stats{Physical: memory.Usage{Percent: 99}}, nil
		}, func(string, memory.Region) error { t.Error("disabled threshold used old sample"); return nil }, nil)
		advance(time.Second)
		cfg.Auto.ThresholdEnabled = false
		e.Update(cfg)
		close(release)
		synctest.Wait()
		e.Close()
		e.Close()
	})
}

func TestCloseDrainsActiveClean(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := store.DefaultConfig()
		cfg.Auto.IntervalEnabled = true
		cfg.Auto.IntervalMinutes = 1
		release := make(chan struct{})
		finished := false
		calls := 0
		e := New(cfg, nil, func(string, memory.Region) error {
			calls++
			<-release
			return nil
		}, nil)
		advance(time.Minute)
		go func() { e.Close(); finished = true }()
		synctest.Wait()
		if calls != 1 || finished {
			t.Fatal("Close did not wait for the active worker")
		}
		close(release)
		synctest.Wait()
		advance(3 * time.Minute)
		if !finished || calls != 1 {
			t.Fatal("worker did not shut down")
		}
	})
}
