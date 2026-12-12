package system

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Optional service integration check. Never creates, changes, or runs a task.
func TestLiveSchedulerQuery(t *testing.T) {
	if os.Getenv("MEMCLEAN_TEST_TASK_QUERY") != "1" {
		t.Skip("opt-in Windows Task Scheduler read")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := callScheduler(ctx, "read", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Round-trip our generated XML through Windows' own parser on an
	// unregistered in-memory task. Exercises the OS schema without a task write.
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	sid, err := userSID()
	if err != nil {
		t.Fatal(err)
	}
	const path = `C:\Program Files\MemClean\MemClean.exe`
	const parse = `
$ErrorActionPreference = 'Stop'
$service = [Activator]::CreateInstance([type]::GetTypeFromProgID('Schedule.Service'))
$service.Connect()
$definition = $service.NewTask(0)
$definition.XmlText = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String([Console]::In.ReadLine()))
[Console]::Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($definition.XmlText)))
`
	for _, options := range []StartupOptions{{true, false}, {false, true}, {true, true}} {
		data, err := definition(path, sid, options)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NoLogo", "-NonInteractive", "-Command", parse)
		cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString(data) + "\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Windows task parser: %v %s", err, out)
		}
		normalized, err := base64.StdEncoding.DecodeString(string(out))
		if err != nil {
			t.Fatal(err)
		}
		got, err := inspectTask(normalized, path, sid)
		if err != nil || got != options {
			t.Fatalf("Windows task XML round trip: %+v %v\n%s", got, err, normalized)
		}
	}
}

func TestMutexLifetime(t *testing.T) {
	sid, err := userSID()
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf(`Local\MemClean.Test.%s.%d`, sid, os.Getpid())
	first, err := acquireNamed(name, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := acquireNamed(name, sid); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("duplicate claim: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := acquireNamed(name, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
}

func TestPrivileges(t *testing.T) {
	if _, err := IsElevated(); err != nil {
		t.Fatal(err)
	}
	marker := errors.New("action result")
	err := WithPrivileges([]string{"SeChangeNotifyPrivilege"}, func() error {
		var token windows.Token
		if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token); err != nil {
			return err
		}
		token.Close()
		return marker
	})
	if !errors.Is(err, marker) {
		t.Fatalf("impersonated action: %v", err)
	}
	err = WithPrivileges([]string{"MemCleanNonexistentPrivilege"}, func() error { return marker })
	if !errors.Is(err, windows.ERROR_NO_SUCH_PRIVILEGE) {
		t.Fatalf("invalid privilege: %v", err)
	}
}

// Read TokenPrivileges independently of AdjustTokenPrivileges/PrivilegeCheck.
func privilegeState(token windows.Token, name string) (present, enabled bool, err error) {
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid); err != nil {
		return false, false, err
	}
	var size uint32
	err = windows.GetTokenInformation(token, windows.TokenPrivileges, nil, 0, &size)
	if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		return false, false, fmt.Errorf("query privilege buffer size: %v", err)
	}
	buf := make([]byte, size)
	if err := windows.GetTokenInformation(token, windows.TokenPrivileges, &buf[0], size, &size); err != nil {
		return false, false, err
	}
	privs := (*windows.Tokenprivileges)(unsafe.Pointer(&buf[0]))
	for _, p := range privs.AllPrivileges() {
		if p.Luid == luid {
			return true, p.Attributes&windows.SE_PRIVILEGE_ENABLED != 0, nil
		}
	}
	return false, false, nil
}

// Runs on a filtered token and on administrators, including accounts with
// individual privileges removed by policy. Does not execute any cleanup.
func TestPrivilegeAssignmentAndIsolation(t *testing.T) {
	for _, name := range []string{
		"SeProfileSingleProcessPrivilege", "SeIncreaseQuotaPrivilege", "SeDebugPrivilege",
		"SeIncreaseWorkingSetPrivilege", "SeChangeNotifyPrivilege",
	} {
		t.Run(name, func(t *testing.T) {
			process := windows.GetCurrentProcessToken()
			present, before, err := privilegeState(process, name)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("process assigned=%t enabled=%t", present, before)
			called := false
			err = WithPrivileges([]string{"SeChangeNotifyPrivilege", name}, func() error {
				called = true
				var thread windows.Token
				if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &thread); err != nil {
					return err
				}
				defer thread.Close()
				_, enabled, err := privilegeState(thread, name)
				if err != nil || !enabled {
					return fmt.Errorf("thread did not enable %s: %v", name, err)
				}
				return nil
			})
			if present && (!called || err != nil) {
				t.Fatalf("assigned privilege failed: called=%v err=%v", called, err)
			}
			if !present && (called || !errors.Is(err, windows.ERROR_NOT_ALL_ASSIGNED)) {
				t.Fatalf("unassigned privilege: called=%v err=%v", called, err)
			}
			if stillPresent, after, err := privilegeState(process, name); err != nil || stillPresent != present || after != before {
				t.Fatalf("changed process token: assigned=%v enabled=%v err=%v", stillPresent, after, err)
			}
		})
	}
}

func TestTaskDefinition(t *testing.T) {
	const sid = "S-1-5-21-11-22-33-1234"
	const exe = `C:\Program Files\My & Go\内存.exe`
	for _, opts := range []StartupOptions{{true, false}, {false, true}, {true, true}} {
		data, err := definition(exe, sid, opts)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(data), "<Arguments>--from-scheduled-task</Arguments>") != 1 || strings.Contains(string(data), exe) {
			t.Fatal("unexpected task action or missing loop guard")
		}
		got, err := inspectTask(append([]byte(`<?xml version="1.0" encoding="UTF-16"?>`), data...), exe, sid)
		if err != nil || got != opts {
			t.Fatalf("task round trip: %+v, %v, %s", got, err, data)
		}
		for _, repl := range [][2]string{
			{"<Command>", "<Command>other.exe</Command><Command>"},
			{"<Arguments>", "<Arguments>/other</Arguments><Arguments>"},
			{"</Exec>", "<Arguments>/payload</Arguments></Exec>"},
			{"</Actions>", "<ComHandler/></Actions>"},
			{"InteractiveToken", "Password"},
			{"内存.exe", "other.exe"},
			{sid, sid + "5"},
		} {
			tampered := strings.ReplaceAll(string(data), repl[0], repl[1])
			if _, err := inspectTask([]byte(tampered), exe, sid); err == nil {
				t.Errorf("accepted changed %s", repl[0])
			}
		}
	}
	for _, exe := range []string{`C:\%Path%\m.exe`, `C:\$(Arg0)\m.exe`, "relative.exe"} {
		if _, err := definition(exe, sid, StartupOptions{true, true}); err == nil {
			t.Errorf("accepted %q", exe)
		}
	}
}

func TestElevatedInstallACL(t *testing.T) {
	for _, tc := range []struct {
		sddl       string
		inside, ok bool
	}{
		{"O:BAG:BAD:P(A;;GA;;;BA)(A;;GRGX;;;BU)", true, true},
		{"O:BAG:BAD:P(A;;GA;;;BA)(A;;GW;;;WD)", true, false},
		{"O:WDD:P(A;;GA;;;BA)", true, false},
		{"O:BAG:BAD:P(A;;GA;;;BA)(A;;0x40;;;WD)", false, false},
		{"O:BAG:BAD:P(A;;GA;;;BA)(A;;0x04;;;BU)", false, true},
		{"O:BAG:BAD:P(A;;GA;;;BA)(A;;0x04;;;BU)", true, false},
	} {
		sd, err := windows.SecurityDescriptorFromString(tc.sddl)
		if err != nil {
			t.Fatal(err)
		}
		if got := checkACL(sd, tc.inside); (got == nil) != tc.ok {
			t.Errorf("checkACL(%s, %t): %v", tc.sddl, tc.inside, got)
		}
	}
	if withinPath(`C:\Program Files`, `C:\Program Files.backup\MemClean\m.exe`) {
		t.Fatal("directory prefix collision")
	}
	if err := requireProtectedInstall(filepath.Join(t.TempDir(), "m.exe")); err == nil {
		t.Fatal("accepted temp installation")
	}
}
