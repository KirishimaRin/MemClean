// Package memory samples Windows memory counters and dispatches native cleaning
// requests. Region values are stable bit flags used in settings and history.
package memory

import (
	"errors"
	"time"
)

type Region uint32

const (
	WorkingSet Region = 1 << iota
	SystemFileCache
	StandbyList
	LowPriorityStandbyList
	ModifiedPageList
	ModifiedFileCache
	RegistryCache
	CombineMemoryLists
	All = WorkingSet | SystemFileCache | StandbyList | LowPriorityStandbyList | ModifiedPageList | ModifiedFileCache | RegistryCache | CombineMemoryLists
)

var (
	ErrUnsupported = errors.New("memory operation unsupported")
	ErrPermission  = errors.New("memory operation permission denied")
)

// Usage expresses physical or paging file capacity in bytes.
type Usage struct {
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Available uint64  `json:"available"`
	Percent   float64 `json:"percent"`
}

// WorkingSetStats describes the system file cache. Its peak is not a limit.
type WorkingSetStats struct {
	CurrentBytes uint64 `json:"currentBytes"`
	PeakBytes    uint64 `json:"peakBytes"`
}

type Stats struct {
	Timestamp        time.Time       `json:"timestamp"`
	Physical         Usage           `json:"physical"`
	PageFile         Usage           `json:"pageFile"`
	SystemWorkingSet WorkingSetStats `json:"systemWorkingSet"`
	// Deprecated: only Used (current) and Total (peak) are populated.
	SystemCache Usage `json:"systemCache"`
}

func (s *Stats) SetSystemWorkingSet(current, peak uint64) {
	s.SystemWorkingSet = WorkingSetStats{CurrentBytes: current, PeakBytes: peak}
	s.SystemCache = Usage{Used: current, Total: peak}
}

func usage(total, used uint64) Usage {
	if total == 0 {
		return Usage{}
	}
	used = min(used, total)
	return Usage{total, used, total - used, float64(used) * 100 / float64(total)}
}

// Privileges lists token privileges that must be enabled for this single
// operation. Volume flushing and registry reconciliation require an admin token.
func Privileges(region Region) []string {
	switch region {
	case WorkingSet, StandbyList, LowPriorityStandbyList, ModifiedPageList, CombineMemoryLists:
		return []string{"SeProfileSingleProcessPrivilege"}
	case SystemFileCache:
		return []string{"SeIncreaseQuotaPrivilege"}
	}
	return nil
}
