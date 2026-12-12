package system

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortableSource(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "普通 & 便携 (x64).exe")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkLocalExecutable(path); err != nil {
		t.Fatalf("local source: %v", err)
	}
	if err := requireProtectedInstall(path); err == nil {
		t.Fatal("accepted a writable portable path as an elevated target")
	}
	if f, err := openRunningImage(path); err == nil {
		f.Close()
		t.Fatal("unrelated file accepted for privileged copy")
	}
	missing := filepath.Join(root, "missing.exe")
	if err := checkLocalExecutable(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing executable: %v", err)
	}
	dir := filepath.Join(root, "folder.exe")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkLocalExecutable(dir); err == nil {
		t.Fatal("accepted a directory")
	}
}

func TestPortableRunningImage(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f, err := openRunningImage(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, err := imageID(exe, f)
	if err != nil || len(id) != 64 {
		t.Fatalf("image ID: %q %v", id, err)
	}
	root, err := taskRoot("S-1-5-21-11-22-33-1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := matchPortableCopy(exe, "S-1-5-21-11-22-33-1234", copyPath(root, strings.Repeat("f", 64))); !errors.Is(err, ErrTaskMismatch) {
		t.Fatalf("accepted a different approved image: %v", err)
	}
}

func TestPortablePublication(t *testing.T) {
	// Exercise the real Windows file/rename path with ordinary test ACLs and
	// inert data. No writes to Program Files or registered tasks.
	root := t.TempDir()
	source := filepath.Join(root, "便携 & test.exe")
	if err := os.WriteFile(source, []byte("first version"), 0600); err != nil {
		t.Fatal(err)
	}
	final := filepath.Join(root, "approved")
	run := func(stage string) error {
		t.Helper()
		if err := os.Mkdir(stage, 0700); err != nil {
			t.Fatal(err)
		}
		src, err := os.Open(source)
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		return stageFiles(src, stage, final, nil)
	}
	if err := run(filepath.Join(root, "pending")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("second version"), 0600); err != nil {
		t.Fatal(err)
	}
	retry := filepath.Join(root, "retry")
	if err := run(retry); err == nil {
		t.Fatal("replaced existing approval")
	}
	if files, err := os.ReadDir(retry); err != nil || len(files) != 0 {
		t.Fatalf("failed publish left files: %v %v", files, err)
	}
	for name, want := range map[string]string{"origin.txt": source, "memclean.exe": "first version"} {
		if got, err := os.ReadFile(filepath.Join(final, name)); err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
}

func TestScheduledPathSyntax(t *testing.T) {
	for _, p := range []string{"", "m.exe", `C:m.exe`, `\root\m.exe`, `\\server\share\m.exe`,
		`\\?\C:\app\m.exe`, `\\.\C:\app\m.exe`, `C:\temp\..\m.exe`,
		`C:\%tmp%\m.exe`, `E:\$(Arg0)\m.exe`, `E:\temp\m.bin:payload.exe`,
		`E:\foo.\m.exe`, `E:\foo \m.exe`, `E:\nul.exe`, `E:\app\app.cmd`,
		"C:\\x\x00.exe", "C:\\bad\n.exe", `C:\bad"\x.exe`} {
		if _, err := definition(p, "S-1-5-21-1", StartupOptions{SkipUAC: true}); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if err := literalExecutable(`E:\Project\memclean\dist\memclean.exe`); err != nil {
		t.Fatal(err)
	}
}

func TestPortableBinding(t *testing.T) {
	hash := func(path, contents string) string {
		id, err := imageID(path, strings.NewReader(contents))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	const exe = `E:\Project\便携\memclean.exe`
	id := hash(exe, "version 1")
	if id == hash(exe, "version 2") || id == hash(`E:\Moved\memclean.exe`, "version 1") {
		t.Fatal("task identity survived replacement or move")
	}
	if id != hash(exe, "version 1") {
		t.Fatal("unstable binding")
	}
}

func TestTaskLoopGuard(t *testing.T) {
	const sid = "S-1-5-21-11-22-33-1234"
	const exe = `E:\Project\memclean\dist\memclean.exe`
	data, err := definition(exe, sid, StartupOptions{SkipUAC: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "<RunLevel>HighestAvailable</RunLevel>") {
		t.Fatal("run level")
	}
	if _, err := validateTask(data, exe, sid, true); err == nil {
		t.Fatal("direct elevated execution in writable directory")
	}
	for _, args := range []string{"--from-scheduled-task --other", "--from-scheduled-task=false", "$(Arg0)", "-wait-pid 1"} {
		other := strings.Replace(string(data), scheduledArguments, args, 1)
		if _, err := inspectTask([]byte(other), exe, sid); !errors.Is(err, ErrTaskMismatch) {
			t.Errorf("bad args %q: %v", args, err)
		}
	}
	old := strings.Replace(string(data), "<Arguments>"+scheduledArguments+"</Arguments>", "", 1)
	if _, err := inspectTask([]byte(old), exe, sid); err != nil {
		t.Fatalf("legacy options: %v", err)
	}
	if _, err := validateTask([]byte(old), exe, sid, true); err == nil {
		t.Fatal("automatic handoff accepted legacy action")
	}
	for _, state := range []string{"false", "0"} {
		other := strings.Replace(string(data), "<Settings>", "<Settings><Enabled>"+state+"</Enabled>", 1)
		if _, err := inspectTask([]byte(other), exe, sid); err == nil {
			t.Errorf("accepted disabled task: %s", state)
		}
	}
}
