//go:build !windows

package node

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/osproc"
)

func TestAssistantBashRunnerStopsLauncherAndResumes(t *testing.T) {
	f := cliTestBash(t)
	t.Setenv("SHELL", "/bin/bash")
	if err := os.Remove(filepath.Join(os.Getenv("HOME"), ".zshrc")); err != nil {
		t.Fatal(err)
	}
	// The login profile is read on macOS, .bashrc elsewhere. Force job control on
	// before Persona's script so the test also works outside a terminal on Linux.
	const profile = `
set -m
export PERSONA_TEST_LAUNCHER_PROFILE=loaded
`
	for _, name := range []string{".bash_profile", ".bashrc"} {
		writeFile(t, filepath.Join(os.Getenv("HOME"), name), profile)
	}
	writeScript(t, filepath.Join(os.Getenv("HOME"), "bin", "claude"), `#!/bin/sh
printf '%s\n' "$@" > "$CLI_FAKE_DIR/launcher-args"
printf '%s\n' "$PERSONA_TEST_LAUNCHER_PROFILE" > "$CLI_FAKE_DIR/launcher-profile"
printf '%s\n' "$$" > "$CLI_FAKE_DIR/launcher-pid"
exec /bin/cat >/dev/null
`, 0700)
	id := newUUID()
	cwd := t.TempDir()
	for _, resume := range []bool{false, true} {
		p, err := f.n.spawnClaude(id, cwd, "claude", resume, false, cliExec())
		if err != nil {
			t.Fatal(err)
		}
		var pid int
		cliWait(t, "launcher process", func() bool {
			pid, _ = strconv.Atoi(strings.TrimSpace(f.file("launcher-pid")))
			return pid > 1
		})
		identity := osproc.Identify(pid)
		t.Cleanup(func() { _ = identity.KillIfStill(pid) })
		group, err := syscall.Getpgid(pid)
		if err != nil || group != p.runner.childPID {
			t.Fatalf("launcher PID %d is in process group %d, want runner child group %d: %v", pid, group, p.runner.childPID, err)
		}
		if f.file("launcher-profile") != "loaded\n" {
			t.Fatal("the interactive shell did not load the launcher's profile")
		}
		if resume && !strings.Contains(f.file("launcher-args"), "--resume\n"+id+"\n") {
			t.Fatal("the shell launcher did not receive the resume flag")
		}
		p.stop()
		select {
		case <-p.exitDone:
		case <-time.After(10 * time.Second):
			t.Fatal("stopped assistant retained its runner")
		}
		cliWait(t, "launcher exit", func() bool { return !identity.StillIs(pid) })
		if err := os.Remove(filepath.Join(os.Getenv("CLI_FAKE_DIR"), "launcher-pid")); err != nil {
			t.Fatal(err)
		}
	}
}
