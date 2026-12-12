package memory

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestSnapshot(t *testing.T) {
	s, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Timestamp.IsZero() || time.Since(s.Timestamp) > time.Minute || s.Physical.Total == 0 {
		t.Fatalf("invalid physical sample: %+v at %s", s.Physical, s.Timestamp)
	}
	if s.SystemCache.Available != 0 || s.SystemCache.Percent != 0 ||
		s.SystemWorkingSet.CurrentBytes != s.SystemCache.Used || s.SystemWorkingSet.PeakBytes != s.SystemCache.Total {
		t.Fatalf("working set compatibility: %+v", s)
	}
	for _, u := range []Usage{s.Physical, s.PageFile} {
		if u.Available > u.Total || u.Used != u.Total-u.Available || u.Percent < 0 || u.Percent > 100 {
			t.Fatalf("inconsistent sample: %+v", u)
		}
	}
}

func TestAggregatePageFiles(t *testing.T) {
	var response [96]byte
	binary.LittleEndian.PutUint32(response[:], 64)
	binary.LittleEndian.PutUint32(response[4:], 100)
	binary.LittleEndian.PutUint32(response[8:], 20)
	binary.LittleEndian.PutUint32(response[68:], 300)
	binary.LittleEndian.PutUint32(response[72:], 80)
	got, err := sumPageFiles(response[:], 4096)
	if err != nil || got != (Usage{400 * 4096, 100 * 4096, 300 * 4096, 25}) {
		t.Fatalf("page files: %+v, %v", got, err)
	}
	for _, empty := range [][]byte{nil, make([]byte, 32)} {
		got, err := sumPageFiles(empty, 4096)
		if got != (Usage{}) || err != nil {
			t.Fatalf("disabled paging: %+v, %v", got, err)
		}
	}
	for _, offset := range []uint32{1, 90, 96, ^uint32(0)} {
		binary.LittleEndian.PutUint32(response[:], offset)
		if _, err := sumPageFiles(response[:], 4096); err == nil {
			t.Fatalf("bad offset %d accepted", offset)
		}
	}
}

func TestNativeCommands(t *testing.T) {
	for r, cmd := range map[Region]uint32{WorkingSet: 2, ModifiedPageList: 3, StandbyList: 4, LowPriorityStandbyList: 5} {
		if got, ok := memoryListCommand(r); !ok || got != cmd {
			t.Errorf("region %d command %d, %v; want %d", r, got, ok, cmd)
		}
	}
	for _, r := range []Region{0, All, 256} {
		if err := CleanRegion(r); err == nil {
			t.Errorf("invalid region %d accepted", r)
		}
	}
	for native, category := range map[error]error{
		windows.STATUS_INVALID_INFO_CLASS: ErrUnsupported, windows.STATUS_NOT_IMPLEMENTED: ErrUnsupported,
		windows.ERROR_ACCESS_DENIED: ErrPermission, windows.STATUS_PRIVILEGE_NOT_HELD: ErrPermission,
	} {
		got := classify(native)
		if !errors.Is(got, native) || !errors.Is(got, category) {
			t.Errorf("native error classification: %v", got)
		}
	}
}

func TestCleanupPrivileges(t *testing.T) {
	for r := Region(1); r <= All; r <<= 1 {
		var want []string
		switch r {
		case WorkingSet, StandbyList, LowPriorityStandbyList, ModifiedPageList, CombineMemoryLists:
			want = []string{"SeProfileSingleProcessPrivilege"}
		case SystemFileCache:
			want = []string{"SeIncreaseQuotaPrivilege"}
		}
		if got := Privileges(r); !slices.Equal(got, want) {
			t.Errorf("region %#x: got %v want %v", r, got, want)
		}
	}
}

func TestWrappedPermissionErrors(t *testing.T) {
	for _, native := range []error{
		windows.ERROR_ACCESS_DENIED, windows.ERROR_ELEVATION_REQUIRED, windows.ERROR_NOT_ALL_ASSIGNED, windows.ERROR_PRIVILEGE_NOT_HELD,
		windows.STATUS_ACCESS_DENIED, windows.STATUS_ELEVATION_REQUIRED, windows.STATUS_NOT_ALL_ASSIGNED, windows.STATUS_PRIVILEGE_NOT_HELD,
	} {
		wrapped := fmt.Errorf("operation: %w", native)
		if got := classify(wrapped); !IsPermission(wrapped) || !errors.Is(got, ErrPermission) || !errors.Is(got, native) {
			t.Errorf("permission error lost: %v", got)
		}
	}
	if IsPermission(errors.New("permission denied")) || IsPermission(windows.ERROR_NO_SUCH_PRIVILEGE) {
		t.Fatal("unrelated failures classified by text or invalid privilege name")
	}
}

func TestNativeStructureSizes(t *testing.T) {
	cacheSize := uintptr(36)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		cacheSize = 64
	}
	if unsafe.Sizeof(memoryStatus{}) != 64 || unsafe.Sizeof(fileCacheInfo{}) != cacheSize {
		t.Fatalf("ABI size mismatch: MEMORYSTATUSEX=%d SYSTEM_FILECACHE_INFORMATION=%d", unsafe.Sizeof(memoryStatus{}), unsafe.Sizeof(fileCacheInfo{}))
	}
}
