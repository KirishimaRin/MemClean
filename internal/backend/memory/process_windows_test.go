package memory

import (
	"context"
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWorkingSetIsNotCapacity(t *testing.T) {
	var s Stats
	for _, peak := range []uint64{1000, 0} {
		s.SetSystemWorkingSet(123, peak)
		if s.SystemWorkingSet != (WorkingSetStats{CurrentBytes: 123, PeakBytes: peak}) || s.SystemCache != (Usage{Used: 123, Total: peak}) {
			t.Fatalf("derived values or clamping: %+v", s)
		}
	}
}

func TestRankProcesses(t *testing.T) {
	ids := []uint32{0, 9, 7, 3, 1, 8, 2, 4}
	next := func() (*windows.ProcessEntry32, error) {
		if len(ids) == 0 {
			return nil, windows.ERROR_NO_MORE_FILES
		}
		p := &windows.ProcessEntry32{ProcessID: ids[0]}
		ids = ids[1:]
		copy(p.ExeFile[:], windows.StringToUTF16("示例.exe"))
		return p, nil
	}
	got, err := rankProcesses(t.Context(), 3, next, func(pid uint32) (uint64, uint64, bool) {
		if pid == 0 {
			t.Fatal("idle process queried")
		}
		if pid == 8 {
			return 0, 0, false
		}
		ws := uint64(10)
		if pid == 9 {
			ws = 20
		}
		return ws, uint64(pid) * 100, true
	})
	if err != nil || len(got) != 3 {
		t.Fatalf("length=%d, err=%v", len(got), err)
	}
	for i, id := range []uint32{9, 1, 2} {
		if got[i].PID != id || got[i].PrivateBytes != uint64(id)*100 || got[i].Name != "示例.exe" {
			t.Fatalf("rank %d: %+v", i, got[i])
		}
	}
}

func TestProcessErrorsAndCancellation(t *testing.T) {
	if _, err := TopProcesses(t.Context(), 0); err == nil {
		t.Fatal("zero limit accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := rankProcesses(ctx, 1, func() (*windows.ProcessEntry32, error) {
		return &windows.ProcessEntry32{ProcessID: 1}, nil
	}, func(uint32) (uint64, uint64, bool) {
		cancel()
		return 1, 0, true
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := TopProcesses(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	_, err = rankProcesses(t.Context(), 1, func() (*windows.ProcessEntry32, error) {
		return nil, windows.ERROR_ACCESS_DENIED
	}, nil)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatal(err)
	}
}

func TestTopProcessesNative(t *testing.T) {
	if unsafe.Sizeof(processMemoryCounters{}) != 8+9*unsafe.Sizeof(uintptr(0)) {
		t.Fatal("unexpected PROCESS_MEMORY_COUNTERS_EX size")
	}
	top, err := TopProcesses(t.Context(), 5)
	if err != nil || len(top) == 0 || len(top) > 5 {
		t.Fatalf("count=%d, err=%v", len(top), err)
	}
	ws, private, ok := processCounters(windows.GetCurrentProcessId())
	if !ok || ws == 0 || private == 0 {
		t.Fatalf("self counters: %d %d %v", ws, private, ok)
	}
	for i, p := range top {
		if p.PID == 0 || p.Name == "" || i > 0 && p.WorkingSetBytes > top[i-1].WorkingSetBytes {
			t.Fatalf("invalid row at %d", i)
		}
	}
}

func BenchmarkTopProcesses5(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := TopProcesses(b.Context(), 5); err != nil {
			b.Fatal(err)
		}
	}
}
