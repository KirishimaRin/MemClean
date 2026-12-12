package memory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

type ProcessMemory struct {
	PID             uint32 `json:"pid"`
	Name            string `json:"name"`
	WorkingSetBytes uint64 `json:"workingSetBytes"`
	PrivateBytes    uint64 `json:"privateBytes"`
}

// PROCESS_MEMORY_COUNTERS_EX uses SIZE_T for all fields after PageFaultCount.
type processMemoryCounters struct {
	Size, PageFaultCount                               uint32
	PeakWorkingSetSize, WorkingSetSize                 uintptr
	QuotaPeakPagedPoolUsage, QuotaPagedPoolUsage       uintptr
	QuotaPeakNonPagedPoolUsage, QuotaNonPagedPoolUsage uintptr
	PagefileUsage, PeakPagefileUsage, PrivateUsage     uintptr
}

var getProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")

func processCounters(pid uint32) (uint64, uint64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0, false
	}
	defer windows.CloseHandle(h)
	var data processMemoryCounters
	data.Size = uint32(unsafe.Sizeof(data))
	ok, _, _ := getProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&data)), uintptr(data.Size))
	return uint64(data.WorkingSetSize), uint64(data.PrivateUsage), ok != 0
}

// TopProcesses takes one synchronous read-only sample. Retain only the best
// candidates, and skip protected or already exited processes individually.
func TopProcesses(ctx context.Context, limit int) ([]ProcessMemory, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 {
		return nil, errors.New("process limit must be positive")
	}
	if err := getProcessMemoryInfo.Find(); err != nil {
		return nil, err
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("process snapshot: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	first := true
	return rankProcesses(ctx, limit, func() (*windows.ProcessEntry32, error) {
		var err error
		if first {
			err = windows.Process32First(snapshot, &entry)
			first = false
		} else {
			err = windows.Process32Next(snapshot, &entry)
		}
		return &entry, err
	}, processCounters)
}

func rankProcesses(ctx context.Context, limit int, next func() (*windows.ProcessEntry32, error), counters func(uint32) (uint64, uint64, bool)) ([]ProcessMemory, error) {
	top := make([]ProcessMemory, 0, min(32, limit))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, err := next()
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return top, nil
		}
		if err != nil {
			return nil, fmt.Errorf("enumerate processes: %w", err)
		}
		if entry.ProcessID == 0 {
			continue
		}
		ws, private, ok := counters(entry.ProcessID)
		if !ok {
			continue
		}
		item := ProcessMemory{PID: entry.ProcessID, WorkingSetBytes: ws, PrivateBytes: private}
		i, _ := slices.BinarySearchFunc(top, item, func(a, b ProcessMemory) int {
			if n := cmp.Compare(b.WorkingSetBytes, a.WorkingSetBytes); n != 0 {
				return n
			}
			return cmp.Compare(a.PID, b.PID)
		})
		if i >= limit {
			continue
		}
		item.Name = windows.UTF16ToString(entry.ExeFile[:])
		if len(top) == limit {
			top = top[:limit-1]
		}
		top = slices.Insert(top, i, item)
	}
}
