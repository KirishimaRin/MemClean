package system

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A portable directory may be writable by a limited token. Only an explicit,
// already elevated settings change may publish a copy under Program Files.
// Neither a path from the settings file nor an arbitrary executable supplied
// by a caller is ever copied.
var sameMappedFile = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtAreMappedFilesTheSame")

// Pin the source for the entire copy and check the OS image identity. Opening
// os.Executable alone could pick up a replacement after a rename.
func openRunningImage(exe string) (*os.File, error) {
	if err := checkLocalExecutable(exe); err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(exe), windows.GENERIC_READ,
		windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	if err := verifyRunningImage(h); err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("verify running MemClean image: %w", err)
	}
	return os.NewFile(uintptr(h), exe), nil
}

func verifyRunningImage(h windows.Handle) error {
	if err := sameMappedFile.Find(); err != nil {
		return err
	}
	var module windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module); err != nil {
		return err
	}
	mapping, err := windows.CreateFileMapping(h, nil, windows.PAGE_READONLY, 0, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(mapping)
	view, err := windows.MapViewOfFile(mapping, windows.FILE_MAP_READ, 0, 0, 1)
	if err != nil {
		return err
	}
	defer windows.UnmapViewOfFile(view)
	status, _, _ := sameMappedFile.Call(uintptr(module), view)
	if status != 0 {
		return fmt.Errorf("file differs from the running executable (NTSTATUS %#x)", uint32(status))
	}
	return nil
}

// The directory name commits to both the original location and its bytes.
// Moving or replacing the portable EXE requires a new administrator approval.
func imageID(source string, r io.Reader) (string, error) {
	sum := sha256.New()
	io.WriteString(sum, strings.ToUpper(source)+"\x00")
	if _, err := io.Copy(sum, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func taskRoot(sid string) (string, error) {
	pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(pf, "MemClean", "Scheduled", sid), nil
}

func copyPath(root, id string) string {
	return filepath.Join(root, id, "memclean.exe")
}

func verifyCopy(path, source string) error {
	if err := requireProtectedInstall(path); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	id, err := imageID(source, f)
	if err != nil {
		return err
	}
	if id != filepath.Base(filepath.Dir(path)) {
		return errors.New("scheduled copy checksum mismatch")
	}
	return nil
}

// Resolve the portable source only when the settings UI is itself running
// from the snapshot. Never use this metadata as a privileged launch target.
func originalPath(exe, root string) (string, error) {
	if !withinPath(root, exe) {
		return exe, nil
	}
	if err := requireProtectedInstall(exe); err != nil {
		return "", err
	}
	if !strings.EqualFold(exe, copyPath(root, filepath.Base(filepath.Dir(exe)))) {
		return "", errors.New("unrecognized scheduled copy")
	}
	origin := filepath.Join(filepath.Dir(exe), "origin.txt")
	if err := checkInstallPath(origin, root); err != nil {
		return "", err
	}
	data, err := os.ReadFile(origin)
	if err != nil {
		return "", err
	}
	source := string(data)
	if err := literalExecutable(source); err != nil {
		return "", err
	}
	if err := verifyCopy(exe, source); err != nil {
		return "", err
	}
	return source, nil
}

func protectedTarget(exe, root string) (string, error) {
	if err := checkLocalExecutable(exe); err != nil {
		return "", err
	}
	if err := requireProtectedInstall(exe); err == nil {
		if _, err := originalPath(exe, root); err != nil {
			return "", err
		}
		return exe, nil
	}
	f, err := openRunningImage(exe)
	if err != nil {
		return "", err
	}
	defer f.Close()
	id, err := imageID(exe, f)
	if err != nil {
		return "", err
	}
	path := copyPath(root, id)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if err := publishCopy(f, path); err != nil {
		return "", err
	}
	source, err := originalPath(path, root)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(source, exe) {
		return "", ErrTaskMismatch
	}
	return path, nil
}

// Create each component only after checking its parent. An existing copy
// is immutable. Never overwrite a different version or follow a junction.
func publishCopy(src *os.File, target string) error {
	pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return err
	}
	dir := filepath.Dir(target)
	root := filepath.Dir(dir)
	if !withinPath(pf, root) {
		return errors.New("unprotected scheduled copy destination")
	}
	if err := checkInstallPath(pf, pf); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;GRGX;;;BU)")
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	rel, err := filepath.Rel(pf, root)
	if err != nil {
		return err
	}
	parent := pf
	for _, part := range strings.Split(rel, `\`) {
		parent = filepath.Join(parent, part)
		err := windows.CreateDirectory(windows.StringToUTF16Ptr(parent), sa)
		if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return err
		}
		if err := checkInstallPath(parent, pf); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(dir); err == nil {
		return nil // caller verifies the existing origin, digest and ACL
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The task must never reference a half-published pair. Publish both with
	// one non-replacing directory rename under the checked parent.
	stage := filepath.Join(root, ".pending-"+rand.Text())
	if err := windows.CreateDirectory(windows.StringToUTF16Ptr(stage), sa); err != nil {
		return err
	}
	defer os.Remove(stage)
	if err := checkInstallPath(stage, pf); err != nil {
		return err
	}
	return stageFiles(src, stage, dir, sa)
}

func stageFiles(src *os.File, stage, final string, sa *windows.SecurityAttributes) error {
	origin := filepath.Join(stage, "origin.txt")
	if err := writeCopyFile(origin, strings.NewReader(src.Name()), sa); err != nil {
		return err
	}
	defer os.Remove(origin)
	image := filepath.Join(stage, "memclean.exe")
	if err := writeCopyFile(image, src, sa); err != nil {
		return err
	}
	defer os.Remove(image)
	return windows.MoveFile(windows.StringToUTF16Ptr(stage), windows.StringToUTF16Ptr(final))
}

func writeCopyFile(path string, src io.Reader, sa *windows.SecurityAttributes) error {
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_WRITE, 0, sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	out := os.NewFile(uintptr(h), path)
	_, err = io.Copy(out, src)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

// An alternative task command is accepted only for this exact portable
// image's approved, protected copy. No disk access uses an XML-supplied path.
func matchPortableCopy(exe, sid, command string) error {
	root, err := taskRoot(sid)
	if err != nil {
		return err
	}
	if !withinPath(root, command) {
		return ErrTaskMismatch
	}
	f, err := openRunningImage(exe)
	if err != nil {
		return err
	}
	defer f.Close()
	id, err := imageID(exe, f)
	if err != nil {
		return err
	}
	expected := copyPath(root, id)
	if !strings.EqualFold(command, expected) {
		return ErrTaskMismatch
	}
	return verifyCopy(expected, exe)
}
