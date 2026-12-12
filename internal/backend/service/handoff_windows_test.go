package service

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"memclean/internal/backend/system"
)

// Exercise the real MyGo v0.10.0 listener without creating a window. Neither
// subprocess uses the production application name, mutex or data directory.
func TestMyGoLockHandoff(t *testing.T) {
	const key = "MEMCLEAN_TEST_LOCK_OWNER"
	if mode := os.Getenv(key); mode != "" {
		mygo.App.SetName("MemClean.Test." + os.Getenv("XDG_RUNTIME_DIR"))
		if mode == "host" {
			if !mygo.App.RequestSingleInstanceLock() {
				t.Fatal("test lock already held")
			}
			fmt.Print("!")
			_, _ = io.Copy(io.Discard, os.Stdin)
			return
		}
		pid, err := strconv.ParseUint(mode, 10, 32)
		if err != nil {
			t.Fatal(err)
		}
		if mygo.App.RequestSingleInstanceLock() {
			t.Fatal("expected an immediate launch to be forwarded to the host")
		}
		fmt.Print("!")
		if err := system.WaitForProcessExit(uint32(pid), 8*time.Second); err != nil {
			t.Fatal(err)
		}
		if !mygo.App.RequestSingleInstanceLock() {
			t.Fatal("replacement could not take over after host exit")
		}
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dir := t.TempDir()
	start := func(mode string) (*exec.Cmd, io.WriteCloser, io.Reader) {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMyGoLockHandoff$")
		cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+dir, key+"="+mode)
		cmd.Stderr = os.Stderr
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		var ready [1]byte
		if _, err := io.ReadFull(out, ready[:]); err != nil || ready[0] != '!' {
			in.Close()
			rest, _ := io.ReadAll(out)
			t.Fatalf("%s failed to reach handoff: %s%s (%v)", mode, ready, rest, cmd.Wait())
		}
		return cmd, in, out
	}
	host, stop, hostOut := start("host")
	defer stop.Close()
	next, in, nextOut := start(strconv.Itoa(host.Process.Pid))
	in.Close()
	stop.Close()
	for _, child := range []struct {
		cmd *exec.Cmd
		out io.Reader
	}{{host, hostOut}, {next, nextOut}} {
		rest, _ := io.ReadAll(child.out)
		if err := child.cmd.Wait(); err != nil {
			t.Errorf("handoff: %v %s", err, rest)
		}
	}
}
