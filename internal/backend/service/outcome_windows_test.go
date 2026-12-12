package service

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/store"
)

func TestBatchOutcomeAndEvent(t *testing.T) {
	for _, tc := range []struct {
		want          string
		first, second error
	}{
		{OutcomeSucceeded, nil, nil},
		{OutcomePartial, nil, memory.ErrPermission},
		{OutcomeDenied, memory.ErrPermission, memory.ErrPermission},
		{OutcomeFailed, memory.ErrUnsupported, memory.ErrPermission},
		{OutcomeFailed, errors.New("failed"), errors.New("failed")},
	} {
		t.Run(tc.want, func(t *testing.T) {
			s := openTest(t, func() (memory.Stats, error) { return memory.Stats{}, errors.New("sampling failed") }, func(r memory.Region) error {
				if r == memory.WorkingSet {
					return tc.first
				}
				return tc.second
			})
			ch, off := Subscribe(s)
			defer off()
			rep, err := s.Clean(t.Context(), uint32(memory.WorkingSet|memory.SystemFileCache))
			if err != nil || rep.Outcome != tc.want || rep.Result.FreedBytes != 0 || rep.Result.BeforeError == "" {
				t.Fatalf("report: %+v %v", rep, err)
			}
			ev := <-ch
			if ev.Report == nil || ev.Report.Outcome != tc.want || BatchOutcome(s.History(1)[0].Items) != tc.want {
				t.Fatalf("report/event/history mismatch: %+v", ev)
			}
		})
	}
	if BatchOutcome(nil) != OutcomeFailed || BatchOutcome([]store.RegionResult{{Status: "canceled"}}) != OutcomeFailed {
		t.Fatal("empty/canceled batch succeeded")
	}
}

func TestServiceDenialPauseAndRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts atomic.Int32
		s := openTest(t, func() (memory.Stats, error) { return memory.Stats{Physical: memory.Usage{Percent: 96}}, nil }, func(memory.Region) error {
			if attempts.Add(1) <= 2 {
				return memory.ErrPermission
			}
			return nil
		})
		ch, off := Subscribe(s)
		defer off()
		cfg := s.Config()
		cfg.Auto.PauseOnFullscreen = false
		cfg.Regions = memory.WorkingSet
		cfg.Auto.ThresholdEnabled = true
		cfg.Auto.CooldownSeconds = 1
		if err := s.UpdateConfig(cfg); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if !s.AutoCleanStatus().PermissionPaused || attempts.Load() != 2 {
			t.Fatalf("expected two auto denials, got %d", attempts.Load())
		}
		var events, denials int
		for len(ch) > 0 {
			e := <-ch
			if e.Kind == "auto_status" && e.AutoReason == "permission_denied" {
				events++
			}
			if e.Kind == "clean" && e.Report.Outcome == OutcomeDenied {
				denials++
			}
		}
		if events != 1 || denials != 2 {
			t.Fatalf("events=%d denials=%d", events, denials)
		}
		if err := s.PauseAutoClean(5); err != nil {
			t.Fatal(err)
		}
		rep, err := s.Clean(t.Context(), uint32(memory.WorkingSet))
		if err != nil || rep.Outcome != OutcomeSucceeded || s.AutoCleanStatus().PermissionPaused {
			t.Fatalf("manual recovery: %+v %v", rep, err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if attempts.Load() != 3 || s.AutoCleanStatus().PausedUntil.IsZero() {
			t.Fatal("manual clean canceled timed pause")
		}
		if err := s.ResumeAutoClean(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if attempts.Load() != 4 {
			t.Fatalf("resume: %d", attempts.Load())
		}
		Close(s)
		if !errors.Is(s.PauseAutoClean(1), ErrClosed) || !errors.Is(s.ResumeAutoClean(), ErrClosed) {
			t.Fatal("controls used after close")
		}
	})
}
