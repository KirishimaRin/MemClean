// Package policy defines the batch order and accounting used for cleanup.
package policy

import "memclean/internal/backend/memory"

// Visit flushes writers before purging standby pages and visits each selected bit once.
func Visit(regions memory.Region, action func(memory.Region)) {
	for _, r := range [...]memory.Region{
		memory.WorkingSet, memory.SystemFileCache, memory.ModifiedFileCache, memory.ModifiedPageList,
		memory.RegistryCache, memory.CombineMemoryLists, memory.LowPriorityStandbyList, memory.StandbyList,
	} {
		if regions&r != 0 {
			action(r)
		}
	}
}

// Released is the observed increase in physical memory available to programs.
func Released(before, after memory.Stats) uint64 {
	if after.Physical.Available > before.Physical.Available {
		return after.Physical.Available - before.Physical.Available
	}
	return 0
}
