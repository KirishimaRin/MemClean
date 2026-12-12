package memory

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var setSystemFileCacheSize = kernel32.NewProc("SetSystemFileCacheSize")

// memoryListCommand maps Region values to SYSTEM_MEMORY_LIST_COMMAND.
func memoryListCommand(region Region) (uint32, bool) {
	switch region {
	case WorkingSet:
		return 2, true // MemoryEmptyWorkingSets
	case ModifiedPageList:
		return 3, true // MemoryFlushModifiedList
	case StandbyList:
		return 4, true // MemoryPurgeStandbyList
	case LowPriorityStandbyList:
		return 5, true // MemoryPurgeLowPriorityStandbyList
	default:
		return 0, false
	}
}

// CleanRegion executes exactly one selected operation; the caller arranges
// privileges and serializes batches. Once entered a native call runs to completion.
func CleanRegion(region Region) error {
	if cmd, ok := memoryListCommand(region); ok {
		return classify(windows.NtSetSystemInformation(windows.SystemMemoryListInformation, unsafe.Pointer(&cmd), uint32(unsafe.Sizeof(cmd))))
	}
	switch region {
	case SystemFileCache:
		// SIZE_T(-1) for both bounds flushes the cache. Zero flags preserve limits.
		ok, _, err := setSystemFileCacheSize.Call(^uintptr(0), ^uintptr(0), 0)
		if ok == 0 {
			return classify(err)
		}
		return nil
	case ModifiedFileCache:
		return flushVolumeCaches()
	case RegistryCache:
		v := windows.RtlGetVersion()
		if v.MajorVersion < 6 || v.MajorVersion == 6 && v.MinorVersion < 3 {
			return fmt.Errorf("%w: registry reconciliation requires Windows 8.1", ErrUnsupported)
		}
		return classify(windows.NtSetSystemInformation(windows.SystemRegistryReconciliationInformation, nil, 0))
	case CombineMemoryLists:
		if windows.RtlGetVersion().MajorVersion < 10 {
			return fmt.Errorf("%w: memory combining requires Windows 10", ErrUnsupported)
		}
		var info struct { // MEMORY_COMBINE_INFORMATION_EX
			Event         windows.Handle
			PagesCombined uintptr
			Flags         uint32
		}
		return classify(windows.NtSetSystemInformation(windows.SystemCombinePhysicalMemoryInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info))))
	default:
		return fmt.Errorf("invalid individual region %#x", region)
	}
}

func classify(err error) error {
	switch {
	case errors.Is(err, windows.STATUS_INVALID_INFO_CLASS), errors.Is(err, windows.STATUS_NOT_IMPLEMENTED),
		errors.Is(err, windows.STATUS_NOT_SUPPORTED), errors.Is(err, windows.ERROR_NOT_SUPPORTED):
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	case IsPermission(err):
		return fmt.Errorf("%w: %w", ErrPermission, err)
	default:
		return err
	}
}

// IsPermission also covers token adjustment failures before CleanRegion runs,
// and errors wrapped by individual volume operations.
func IsPermission(err error) bool {
	return errors.Is(err, ErrPermission) || errors.Is(err, fs.ErrPermission) || errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.STATUS_ACCESS_DENIED) || errors.Is(err, windows.ERROR_ELEVATION_REQUIRED) ||
		errors.Is(err, windows.STATUS_ELEVATION_REQUIRED) || IsMissingPrivilege(err)
}

// IsMissingPrivilege distinguishes a missing token right from an access check.
func IsMissingPrivilege(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_ALL_ASSIGNED) || errors.Is(err, windows.STATUS_NOT_ALL_ASSIGNED) ||
		errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) || errors.Is(err, windows.STATUS_PRIVILEGE_NOT_HELD)
}

// Enumerating volume GUIDs includes fixed disks mounted only in directories.
// Keep trying other disks after an individual open/flush error.
func flushVolumeCaches() error {
	var name [windows.MAX_PATH]uint16
	search, err := windows.FindFirstVolume(&name[0], uint32(len(name)))
	if err != nil {
		return fmt.Errorf("FindFirstVolume: %w", classify(err))
	}
	defer windows.FindVolumeClose(search)
	var problems []error
	flushed := 0
	for {
		if windows.GetDriveType(&name[0]) == windows.DRIVE_FIXED {
			volume := strings.TrimSuffix(windows.UTF16ToString(name[:]), `\`)
			if err := flushVolume(volume); err != nil {
				problems = append(problems, fmt.Errorf("%s: %w", volume, classify(err)))
			} else {
				flushed++
			}
		}
		err := windows.FindNextVolume(search, &name[0], uint32(len(name)))
		if err != nil {
			if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				problems = append(problems, fmt.Errorf("FindNextVolume: %w", classify(err)))
			}
			break
		}
	}
	if len(problems) != 0 {
		return fmt.Errorf("flushed %d fixed volumes: %w", flushed, errors.Join(problems...))
	}
	if flushed == 0 {
		return fmt.Errorf("%w: no fixed disk volumes", ErrUnsupported)
	}
	return nil
}

func flushVolume(path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.FlushFileBuffers(h)
}
