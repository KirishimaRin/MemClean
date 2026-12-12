package system

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

type StartupOptions struct {
	AutoStart bool `json:"autoStart"`
	SkipUAC   bool `json:"skipUAC"`
}

// ScheduledTaskFlag is a flag.FlagSet name, without leading hyphens.
const ScheduledTaskFlag = "from-scheduled-task"
const scheduledArguments = "--" + ScheduledTaskFlag

var ErrTaskMismatch = errors.New("registered task does not match this MemClean installation")

type taskDefinition struct {
	XMLName  xml.Name `xml:"http://schemas.microsoft.com/windows/2004/02/mit/task Task"`
	Version  string   `xml:"version,attr"`
	Triggers struct {
		List []trigger `xml:",any"`
	} `xml:"Triggers"`
	Principals []principal `xml:"Principals>Principal"`
	Settings   settings    `xml:"Settings"`
	Actions    struct {
		Context string   `xml:"Context,attr,omitempty"`
		List    []action `xml:",any"`
	} `xml:"Actions"`
}

type trigger struct {
	XMLName xml.Name
	Enabled string `xml:"Enabled,omitempty"`
	UserID  string `xml:"UserId"`
}
type principal struct {
	ID        string `xml:"id,attr"`
	UserID    string `xml:"UserId"`
	LogonType string `xml:"LogonType"`
	RunLevel  string `xml:"RunLevel"`
}
type settings struct {
	MultipleInstances  string `xml:"MultipleInstancesPolicy"`
	DisallowBattery    bool   `xml:"DisallowStartIfOnBatteries"`
	StopOnBattery      bool   `xml:"StopIfGoingOnBatteries"`
	AllowOnDemand      string `xml:"AllowStartOnDemand,omitempty"`
	Enabled            string `xml:"Enabled,omitempty"`
	ExecutionTimeLimit string `xml:"ExecutionTimeLimit"`
}
type action struct {
	XMLName xml.Name
	// Keep duplicate elements visible during decoding. Scalar fields would
	// silently accept the last value of a repeated command or argument list.
	Command          []string `xml:"Command"`
	Arguments        []string `xml:"Arguments,omitempty"`
	WorkingDirectory []string `xml:"WorkingDirectory"`
}

func definition(exe, sid string, options StartupOptions) ([]byte, error) {
	if err := literalExecutable(exe); err != nil {
		return nil, err
	}
	task := taskDefinition{Version: "1.2"}
	if options.AutoStart {
		task.Triggers.List = []trigger{{XMLName: xml.Name{Local: "LogonTrigger"}, UserID: sid}}
	}
	level := "LeastPrivilege"
	if options.SkipUAC {
		level = "HighestAvailable"
	}
	task.Principals = []principal{{ID: "InteractiveUser", UserID: sid, LogonType: "InteractiveToken", RunLevel: level}}
	task.Settings = settings{MultipleInstances: "IgnoreNew", ExecutionTimeLimit: "PT0S"}
	task.Actions.Context = task.Principals[0].ID
	task.Actions.List = []action{{
		XMLName: xml.Name{Local: "Exec"}, Command: []string{exe},
		Arguments: []string{scheduledArguments}, WorkingDirectory: []string{filepath.Dir(exe)},
	}}
	return xml.Marshal(task)
}

func inspectTask(data []byte, exe, sid string) (StartupOptions, error) {
	return validateTask(data, exe, sid, false)
}

func validateTask(data []byte, exe, sid string, launching bool) (StartupOptions, error) {
	var task taskDefinition
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		// COM returns a Unicode string. The pipe transport already encoded it
		// as UTF-8, including a possible Scheduler UTF-16 XML declaration.
		if strings.EqualFold(label, "utf-16") {
			return r, nil
		}
		return nil, fmt.Errorf("unknown scheduled task XML encoding %q", label)
	}
	if err := decoder.Decode(&task); err != nil {
		return StartupOptions{}, err
	}
	wrong := ErrTaskMismatch
	if len(task.Principals) != 1 || len(task.Actions.List) != 1 || len(task.Triggers.List) > 1 {
		return StartupOptions{}, wrong
	}
	p := task.Principals[0]
	if p.LogonType != "InteractiveToken" || !sameUser(p.UserID, sid) || (task.Actions.Context != "" && task.Actions.Context != p.ID) {
		return StartupOptions{}, wrong
	}
	a := task.Actions.List[0]
	if a.XMLName.Local != "Exec" || a.XMLName.Space != task.XMLName.Space ||
		len(a.Command) != 1 || len(a.WorkingDirectory) != 1 || len(a.Arguments) > 1 {
		return StartupOptions{}, wrong
	}
	command := a.Command[0]
	marked := len(a.Arguments) == 1 && a.Arguments[0] == scheduledArguments
	if literalExecutable(command) != nil || !strings.EqualFold(a.WorkingDirectory[0], filepath.Dir(command)) ||
		(len(a.Arguments) == 1 && a.Arguments[0] != "" && !marked) {
		return StartupOptions{}, wrong
	}
	if p.RunLevel != "HighestAvailable" && p.RunLevel != "LeastPrivilege" {
		return StartupOptions{}, wrong
	}
	if !enabled(task.Settings.Enabled) || !enabled(task.Settings.AllowOnDemand) {
		return StartupOptions{}, errors.New("MemClean scheduled task is disabled")
	}
	opts := StartupOptions{SkipUAC: p.RunLevel == "HighestAvailable"}
	for _, tr := range task.Triggers.List {
		if tr.XMLName.Local != "LogonTrigger" || !sameUser(tr.UserID, sid) {
			return StartupOptions{}, wrong
		}
		if enabled(tr.Enabled) {
			opts.AutoStart = true
		}
	}
	// Settings can display legacy actions. Re-save to upgrade them before
	// using the new automatic handoff protocol.
	if launching && opts.SkipUAC && !marked {
		return StartupOptions{}, wrong
	}
	if !strings.EqualFold(command, exe) {
		if !marked {
			return StartupOptions{}, wrong
		}
		if opts.SkipUAC {
			if err := matchPortableCopy(exe, sid, command); err != nil {
				return StartupOptions{}, fmt.Errorf("verify scheduled copy: %w", err)
			}
		} else {
			// The protected copy may still be open after switching to a
			// normal logon task. Refresh should recognize its original path.
			root, err := taskRoot(sid)
			if err != nil {
				return StartupOptions{}, err
			}
			source, err := originalPath(exe, root)
			if err != nil {
				return StartupOptions{}, err
			}
			if !strings.EqualFold(command, source) {
				return StartupOptions{}, wrong
			}
		}
	} else if launching && opts.SkipUAC {
		if err := requireProtectedInstall(exe); err != nil {
			return StartupOptions{}, fmt.Errorf("check scheduled executable: %w", err)
		}
	}
	return opts, nil
}

func enabled(value string) bool { return value == "" || value == "true" || value == "1" }

// Scheduler can normalize a SID to DOMAIN\account on export.
func sameUser(id, sid string) bool {
	if id == sid {
		return true
	}
	if id == "" || strings.HasPrefix(id, "S-") {
		return false
	}
	resolved, _, _, err := windows.LookupSID("", id)
	return err == nil && resolved.String() == sid
}

// Fixed code only. Task XML is passed through an anonymous pipe and treated as
// data. The Scheduler COM registration call installs the definition and ACL
// together; a medium-integrity token may read/run, but cannot edit a high task.
const schedulerScript = `
$ErrorActionPreference = 'Stop'
$PSModuleAutoLoadingPreference = 'None'
try {
    $mode = [Console]::In.ReadLine()
    $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    $name = 'MemClean.' + $sid
    $service = [Activator]::CreateInstance([type]::GetTypeFromProgID('Schedule.Service'))
    $service.Connect()
    $root = $service.GetFolder('\')
    if ($mode -eq 'register' -or $mode -eq 'registerHigh') {
        $data = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String([Console]::In.ReadLine()))
        $flags = 6
        $acl = $null
        if ($mode -eq 'registerHigh') {
            $flags = 22
            $acl = 'O:BAG:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;GRGX;;;' + $sid + ')'
        }
        $null = $root.RegisterTask($name, $data, $flags, $sid, $null, 3, $acl)
    } elseif ($mode -eq 'delete') {
        $root.DeleteTask($name,0)
    } elseif ($mode -eq 'read') {
        $task = $root.GetTask($name)
        [Console]::Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($task.Xml)))
    } elseif ($mode -eq 'run') {
        $task = $root.GetTask($name)
        $expected = [Console]::In.ReadLine()
        if ([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($task.Xml)) -cne $expected) {
            throw 'MemClean task changed after verification'
        }
        if ($task.State -ne 3) { throw 'MemClean task is not ready to start' }
        $running = $task.Run($null)
        if ($null -eq $running) { throw 'Scheduler returned no running task' }
    } else { throw 'Unknown task operation' }
} catch {
    $ex = $_.Exception
    while ($null -ne $ex.InnerException) { $ex = $ex.InnerException }
    if (($ex.HResult -eq -2147024894) -and ($mode -eq 'read' -or $mode -eq 'delete')) { exit 0 }
    [Console]::Error.WriteLine(('Scheduler HRESULT 0x{0:X8}: {1}' -f $ex.HResult, $ex.Message))
    exit 1
}
`

func callScheduler(ctx context.Context, mode string, data []byte) ([]byte, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	// Use the OS binary directly, bypassing PATH and profile startup scripts.
	ps := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", schedulerScript)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = strings.NewReader(mode + "\n" + base64.StdEncoding.EncodeToString(data) + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("task %s: %w (%s)", mode, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// ConfigureStartup registers one per-user, interactive, passwordless task.
// Disabling both options removes the task. HighestAvailable requires an
// already elevated process and an administrator-protected task action.
func ConfigureStartup(ctx context.Context, autoStart, skipUAC bool) error {
	if !autoStart && !skipUAC {
		_, err := callScheduler(ctx, "delete", nil)
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	sid, err := userSID()
	if err != nil {
		return err
	}
	root, err := taskRoot(sid)
	if err != nil {
		return err
	}
	mode := "register"
	if skipUAC {
		elevated, err := IsElevated()
		if err != nil {
			return err
		}
		if !elevated {
			return windows.ERROR_ELEVATION_REQUIRED
		}
		exe, err = protectedTarget(exe, root)
		if err != nil {
			return fmt.Errorf("prepare protected MemClean task: %w", err)
		}
		mode = "registerHigh"
	} else {
		// Switching to ordinary logon must restore the portable executable.
		exe, err = originalPath(exe, root)
		if err != nil {
			return err
		}
		if err := checkLocalExecutable(exe); err != nil {
			return err
		}
	}
	data, err := definition(exe, sid, StartupOptions{autoStart, skipUAC})
	if err != nil {
		return err
	}
	_, err = callScheduler(ctx, mode, data)
	return err
}

// ReadStartup reads the effective settings from Task Scheduler itself.
func ReadStartup(ctx context.Context) (StartupOptions, error) {
	options, _, err := readTask(ctx, false)
	return options, err
}

func readTask(ctx context.Context, launching bool) (StartupOptions, []byte, error) {
	data, err := callScheduler(ctx, "read", nil)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return StartupOptions{}, nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil {
		return StartupOptions{}, nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return StartupOptions{}, nil, err
	}
	sid, err := userSID()
	if err != nil {
		return StartupOptions{}, nil, err
	}
	opts, err := validateTask(raw, exe, sid, launching)
	return opts, raw, err
}

// ErrTaskNotConfigured covers both a missing task and an ordinary logon task.
var ErrTaskNotConfigured = errors.New("elevated MemClean task is not configured")

// RunScheduled waits for the elevated replacement to acknowledge the handoff.
// A successful COM Run alone does not mean that a new instance started.
func RunScheduled(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	options, raw, err := readTask(ctx, true)
	if err != nil {
		return fmt.Errorf("check scheduled launch: %w", err)
	}
	if !options.SkipUAC {
		return ErrTaskNotConfigured
	}
	name, err := handoffName()
	if err != nil {
		return fmt.Errorf("identify scheduled handoff: %w", err)
	}
	return startScheduled(ctx, name, func() error {
		_, err := callScheduler(ctx, "run", raw)
		return err
	})
}
