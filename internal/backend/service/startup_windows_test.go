package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/system"
)

type startupResult struct {
	options system.StartupOptions
	err     error
}

func asyncStartup(ctx context.Context, read func(context.Context) (system.StartupOptions, error)) <-chan startupResult {
	result := make(chan startupResult, 1)
	go func() {
		options, err := read(ctx)
		result <- startupResult{options, err}
	}()
	return result
}

func startupTestService(t *testing.T, read func(context.Context) (system.StartupOptions, error)) *BackendService {
	t.Helper()
	s := openTest(t, memory.Snapshot, func(memory.Region) error { return nil })
	s.startup.read = read
	s.startup.configure = func(context.Context, bool, bool) error {
		return errors.New("unexpected task write")
	}
	return s
}

func TestReadStartupSingleFlightAndTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		s := startupTestService(t, func(context.Context) (system.StartupOptions, error) {
			n := calls.Add(1)
			time.Sleep(time.Second) // virtual time, so all readers can join
			return system.StartupOptions{AutoStart: n > 1}, nil
		})
		var reads [32]<-chan startupResult
		for i := range reads {
			reads[i] = asyncStartup(t.Context(), s.ReadStartup)
		}
		for _, read := range reads {
			if result := <-read; result != (startupResult{}) {
				t.Fatalf("missing task: %+v", result)
			}
		}
		// The TTL starts at completion, even for a successful all-false result.
		time.Sleep(startupTTL - time.Nanosecond)
		if got, err := s.ReadStartup(t.Context()); err != nil || got != (system.StartupOptions{}) || calls.Load() != 1 {
			t.Fatalf("before expiry: %+v %v, calls=%d", got, err, calls.Load())
		}
		time.Sleep(time.Nanosecond)
		if got, err := s.ReadStartup(t.Context()); err != nil || !got.AutoStart || calls.Load() != 2 {
			t.Fatalf("at expiry: %+v %v, calls=%d", got, err, calls.Load())
		}
	})
}

func TestRefreshStartupSharesFailureAndRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unavailable := errors.New("scheduler unavailable")
		var calls atomic.Int32
		s := startupTestService(t, func(context.Context) (system.StartupOptions, error) {
			n := calls.Add(1)
			if n == 2 {
				time.Sleep(time.Second)
				return system.StartupOptions{}, unavailable
			}
			return system.StartupOptions{AutoStart: n == 1, SkipUAC: n == 4}, nil
		})
		if got, err := s.ReadStartup(t.Context()); err != nil || !got.AutoStart {
			t.Fatalf("initial read: %+v %v", got, err)
		}
		first := asyncStartup(t.Context(), s.RefreshStartup)
		synctest.Wait()
		reads := []<-chan startupResult{first}
		for range 8 {
			reads = append(reads, asyncStartup(t.Context(), s.ReadStartup), asyncStartup(t.Context(), s.RefreshStartup))
		}
		for _, read := range reads {
			if got := <-read; !errors.Is(got.err, unavailable) {
				t.Fatalf("shared failure: %+v", got)
			}
		}
		if got, err := s.ReadStartup(t.Context()); err != nil || got != (system.StartupOptions{}) || calls.Load() != 3 {
			t.Fatalf("retry: %+v %v, calls=%d", got, err, calls.Load())
		}
		if got, err := s.RefreshStartup(t.Context()); err != nil || !got.SkipUAC {
			t.Fatalf("forced refresh: %+v %v", got, err)
		}
		if got, err := s.ReadStartup(t.Context()); err != nil || !got.SkipUAC || calls.Load() != 4 {
			t.Fatalf("cached refresh: %+v %v, calls=%d", got, err, calls.Load())
		}
	})
}

func TestConfigureStartupSupersedesQueuedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		s := startupTestService(t, func(context.Context) (system.StartupOptions, error) {
			calls.Add(1)
			return system.StartupOptions{AutoStart: true}, nil
		})
		if _, err := s.ReadStartup(t.Context()); err != nil {
			t.Fatal(err)
		}
		want := system.StartupOptions{SkipUAC: true}
		s.startup.configure = func(_ context.Context, auto, skip bool) error {
			if auto != want.AutoStart || skip != want.SkipUAC {
				t.Errorf("wrong task flags: %t %t", auto, skip)
			}
			time.Sleep(time.Second)
			return nil
		}
		written := make(chan error, 1)
		go func() { written <- s.ConfigureStartup(t.Context(), want) }()
		synctest.Wait() // the writer owns taskSlot
		queued := asyncStartup(t.Context(), s.RefreshStartup)
		synctest.Wait() // the older generation is waiting for the writer
		if err := <-written; err != nil {
			t.Fatal(err)
		}
		if got := <-queued; got.err != nil || got.options != want {
			t.Fatalf("queued reader: %+v", got)
		}
		synctest.Wait()
		if got, err := s.ReadStartup(t.Context()); err != nil || got != want || calls.Load() != 1 {
			t.Fatalf("after write: %+v %v, calls=%d", got, err, calls.Load())
		}
		denied := errors.New("write denied")
		s.startup.configure = func(context.Context, bool, bool) error { return denied }
		if err := s.ConfigureStartup(t.Context(), system.StartupOptions{}); !errors.Is(err, denied) {
			t.Fatalf("failed write: %v", err)
		}
		if got, err := s.ReadStartup(t.Context()); err != nil || got != want || calls.Load() != 1 {
			t.Fatalf("failed write changed cache: %+v %v", got, err)
		}
	})
}

func TestReadStartupHitsUpdatedCacheWhileSchedulerBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := startupTestService(t, func(context.Context) (system.StartupOptions, error) {
			return system.StartupOptions{AutoStart: true, SkipUAC: true}, nil
		})
		s.startup.configure = func(_ context.Context, auto, skip bool) error {
			if auto || skip {
				return errors.New("expected task deletion")
			}
			return nil
		}
		if got, err := s.ReadStartup(t.Context()); err != nil || !got.SkipUAC {
			t.Fatalf("initial read: %+v %v", got, err)
		}
		time.Sleep(startupTTL - time.Second)
		if err := s.ConfigureStartup(t.Context(), system.StartupOptions{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second) // original entry expired, committed value still fresh
		if err := s.enterTask(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer s.leaveTask()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if got, err := s.ReadStartup(ctx); err != nil || got != (system.StartupOptions{}) {
			t.Fatalf("read after removal with busy scheduler: %+v %v", got, err)
		}
	})
}

func TestStartupCallerDeadlineIsIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		s := startupTestService(t, func(ctx context.Context) (system.StartupOptions, error) {
			calls.Add(1)
			time.Sleep(2 * time.Second)
			return system.StartupOptions{AutoStart: true}, ctx.Err()
		})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		first := asyncStartup(ctx, s.ReadStartup)
		synctest.Wait()
		second := asyncStartup(t.Context(), s.ReadStartup)
		if got := <-first; !errors.Is(got.err, context.DeadlineExceeded) {
			t.Fatalf("first caller: %+v", got)
		}
		if got := <-second; got.err != nil || !got.options.AutoStart || calls.Load() != 1 {
			t.Fatalf("surviving caller: %+v, calls=%d", got, calls.Load())
		}
		if _, err := s.ReadStartup(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expired caller served from cache: %v", err)
		}
	})
}

func TestStartupLateResultCannotCompleteNewGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		s := startupTestService(t, func(ctx context.Context) (system.StartupOptions, error) {
			if calls.Add(1) == 1 {
				<-ctx.Done()
				time.Sleep(time.Second) // stale response races with the retry
				return system.StartupOptions{AutoStart: true}, nil
			}
			return system.StartupOptions{SkipUAC: true}, nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		old := asyncStartup(ctx, s.ReadStartup)
		synctest.Wait()
		cancel()
		if got := <-old; !errors.Is(got.err, context.Canceled) {
			t.Fatalf("abandoned query: %+v", got)
		}
		for range 2 {
			got, err := s.ReadStartup(t.Context())
			if err != nil || got != (system.StartupOptions{SkipUAC: true}) || calls.Load() != 2 {
				t.Fatalf("stale result: %+v %v, calls=%d", got, err, calls.Load())
			}
		}
	})
}

func TestStartupCloseCancelsQueryAndRejectsCachedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := startupTestService(t, func(ctx context.Context) (system.StartupOptions, error) {
			<-ctx.Done()
			return system.StartupOptions{}, ctx.Err()
		})
		pending := asyncStartup(t.Context(), s.ReadStartup)
		synctest.Wait()
		Close(s)
		if got := <-pending; !errors.Is(got.err, ErrClosed) {
			t.Fatalf("shutdown: %+v", got)
		}
		other := startupTestService(t, func(context.Context) (system.StartupOptions, error) {
			return system.StartupOptions{AutoStart: true}, nil
		})
		if _, err := other.ReadStartup(t.Context()); err != nil {
			t.Fatal(err)
		}
		Close(other)
		if _, err := other.ReadStartup(t.Context()); !errors.Is(err, ErrClosed) {
			t.Fatalf("cached result after close: %v", err)
		}
		if _, err := other.RefreshStartup(t.Context()); !errors.Is(err, ErrClosed) {
			t.Fatalf("refresh after close: %v", err)
		}
	})
}
