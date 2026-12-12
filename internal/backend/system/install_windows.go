package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const trustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"

func trustedWriter(sid *windows.SID) bool {
	return sid != nil && (sid.IsWellKnown(windows.WinLocalSystemSid) ||
		sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) || sid.String() == trustedInstaller)
}

// Reject both replaceable binaries and install directories in which a limited
// user could plant files. The drive root may allow creating sibling folders.
func checkACL(sd *windows.SECURITY_DESCRIPTOR, installTree bool) error {
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if !trustedWriter(owner) {
		return errors.New("owner can change install permissions")
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if acl == nil {
		return errors.New("unrestricted install permissions")
	}
	// Includes FILE_DELETE_CHILD (0x40) and write access to reparse attributes.
	var mutable windows.ACCESS_MASK = windows.GENERIC_ALL | windows.GENERIC_WRITE |
		windows.DELETE | windows.WRITE_DAC | windows.WRITE_OWNER | windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_EA | 0x40
	if installTree {
		mutable |= windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("unsupported access rule on install path")
		}
		if ace.Mask&mutable != 0 && !trustedWriter((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
			return errors.New("install path grants write access outside the administrator group")
		}
	}
	return nil
}

func withinPath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// Task Scheduler expands both environment strings and $(ArgN). Validate the
// literal path before using it for any filesystem access or XML generation.
func literalExecutable(exe string) error {
	if !utf8.ValidString(exe) || len(filepath.VolumeName(exe)) != 2 || !filepath.IsAbs(exe) ||
		!((exe[0] >= 'a' && exe[0] <= 'z') || (exe[0] >= 'A' && exe[0] <= 'Z')) ||
		!strings.EqualFold(filepath.Ext(exe), ".exe") || filepath.Clean(exe) != exe ||
		strings.ContainsAny(exe, "%\x00\r\n\t\"<>|?*") || strings.Contains(exe, "$(") ||
		strings.Contains(exe[2:], ":") || !filepath.IsLocal(exe[3:]) {
		return errors.New("scheduled execution requires a literal absolute local .exe path")
	}
	for _, part := range strings.Split(exe[3:], `\`) {
		// Device names may remain reserved even with an extension.
		stem, _, _ := strings.Cut(part, ".")
		if strings.TrimRight(part, ". ") != part || (stem != "" && !filepath.IsLocal(strings.TrimRight(stem, " "))) {
			return errors.New("ambiguous scheduled executable path")
		}
	}
	return nil
}

func checkLocalExecutable(exe string) error {
	if err := literalExecutable(exe); err != nil {
		return err
	}
	if err := checkInstallPath(exe, ""); err != nil {
		return err
	}
	fi, err := os.Stat(exe)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New("scheduled executable is not a regular file")
	}
	return nil
}

func requireProtectedInstall(exe string) error {
	if err := literalExecutable(exe); err != nil {
		return err
	}
	var root string
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_ProgramFilesX64} {
		dir, err := windows.KnownFolderPath(id, 0)
		if err == nil && withinPath(dir, exe) {
			root = dir
			break
		}
	}
	if root == "" {
		return errors.New("scheduled target is outside protected Program Files")
	}
	return checkInstallPath(exe, root)
}

// An empty protectedRoot validates only the location of a portable source.
// The actual elevated action always requires full owner and ACL validation.
func checkInstallPath(exe, protectedRoot string) error {
	drive, err := windows.UTF16PtrFromString(filepath.VolumeName(exe) + `\`)
	if err != nil {
		return err
	}
	switch windows.GetDriveType(drive) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
	default:
		return errors.New("scheduled execution requires a local disk")
	}
	// Start at the root so a checked ancestor cannot be swapped between checks.
	var ancestors []string
	for path := filepath.Clean(exe); ; path = filepath.Dir(path) {
		ancestors = append(ancestors, path)
		if path == filepath.Dir(path) {
			break
		}
	}
	for i := len(ancestors) - 1; i >= 0; i-- {
		path := ancestors[i]
		attr, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
		if err != nil {
			return err
		}
		if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("redirected install path: %s", path)
		}
		if protectedRoot == "" {
			continue
		}
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
			windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			return err
		}
		if err := checkACL(sd, withinPath(protectedRoot, path)); err != nil {
			return fmt.Errorf("unsafe install path %s: %w", path, err)
		}
	}
	return nil
}
