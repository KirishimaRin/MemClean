package memory

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var kernel32 = windows.NewLazySystemDLL("kernel32.dll")
var globalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")

// Win32 MEMORYSTATUSEX. All capacities are bytes, including under WOW64.
type memoryStatus struct {
	Length, Load                 uint32
	TotalPhys, AvailPhys         uint64
	TotalPageFile, AvailPageFile uint64
	TotalVirtual, AvailVirtual   uint64
	AvailExtendedVirtual         uint64
}

// SYSTEM_FILECACHE_INFORMATION uses SIZE_T, not ULONG, for working set sizes.
type fileCacheInfo struct {
	CurrentSize, PeakSize             uintptr
	PageFaultCount                    uint32
	Minimum, Maximum                  uintptr
	CurrentTransition, PeakTransition uintptr
	TransitionRePurposeCount, Flags   uint32
}

// Snapshot returns a complete sample. All-zero paging counters are valid when
// Windows has no paging file. MEMORYSTATUSEX page-file fields measure commit,
// so obtain the actual on-disk page files from SystemPageFileInformation.
func Snapshot() (Stats, error) {
	var stat memoryStatus
	stat.Length = uint32(unsafe.Sizeof(stat))
	ok, _, err := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&stat)))
	if ok == 0 {
		return Stats{}, fmt.Errorf("GlobalMemoryStatusEx: %w", err)
	}
	var cache fileCacheInfo
	if err := windows.NtQuerySystemInformation(windows.SystemFileCacheInformation, unsafe.Pointer(&cache), uint32(unsafe.Sizeof(cache)), nil); err != nil {
		return Stats{}, fmt.Errorf("SystemFileCacheInformation: %w", err)
	}
	pageFile, err := pageFileUsage()
	if err != nil {
		return Stats{}, fmt.Errorf("SystemPageFileInformation: %w", err)
	}
	sample := Stats{
		Timestamp: time.Now().UTC(),
		Physical:  usage(stat.TotalPhys, stat.TotalPhys-min(stat.TotalPhys, stat.AvailPhys)),
		PageFile:  pageFile,
	}
	sample.SetSystemWorkingSet(uint64(cache.CurrentSize), uint64(cache.PeakSize))
	return sample, nil
}

func pageFileUsage() (Usage, error) {
	// A typical machine has one record and fits in the initial buffer.
	for size := uint32(1024); size <= 1<<20; {
		buf := make([]byte, size)
		var n uint32
		err := windows.NtQuerySystemInformation(windows.SystemPageFileInformation, unsafe.Pointer(&buf[0]), size, &n)
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) || errors.Is(err, windows.STATUS_BUFFER_TOO_SMALL) {
			size = max(size*2, n)
			continue
		}
		if err != nil {
			return Usage{}, err
		}
		if n > size {
			return Usage{}, errors.New("invalid page file response size")
		}
		return sumPageFiles(buf[:n], uint64(os.Getpagesize()))
	}
	return Usage{}, errors.New("page file response exceeds 1 MiB")
}

// Each SYSTEM_PAGEFILE_INFORMATION starts with four ULONGs. The name and
// pointer-width-dependent tail are unused. NextEntryOffset skips both.
func sumPageFiles(buf []byte, pageSize uint64) (Usage, error) {
	var total, used uint64
	for len(buf) > 0 {
		if len(buf) < 16 {
			return Usage{}, errors.New("truncated page file record")
		}
		next := binary.LittleEndian.Uint32(buf)
		total += uint64(binary.LittleEndian.Uint32(buf[4:]))
		used += uint64(binary.LittleEndian.Uint32(buf[8:]))
		if next == 0 {
			break
		}
		if next < 16 || uint64(next) >= uint64(len(buf)) {
			return Usage{}, errors.New("invalid next page file offset")
		}
		buf = buf[next:]
	}
	return usage(total*pageSize, used*pageSize), nil
}
