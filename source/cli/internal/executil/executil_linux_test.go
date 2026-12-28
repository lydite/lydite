package executil

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// hasTerminal answers for the process's own controlling terminal, so each
// answer is read in a child started in a session of its own: one given a
// pseudo-terminal, one given none.
func TestHasTerminalIsWhetherTheProcessHasAControllingTerminal(t *testing.T) {
	if os.Getenv("LYDITE_REPORT_TERMINAL") != "" {
		fmt.Printf("terminal=%v\n", hasTerminal())
		return
	}
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ptmx.Close() }()
	fd := int(ptmx.Fd()) // #nosec G115 -- a file descriptor
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tty.Close() }()

	for _, terminal := range []bool{true, false} {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$") // #nosec G204 -- this test's own binary
		cmd.Env = append(os.Environ(), "LYDITE_REPORT_TERMINAL=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if terminal {
			// Ctty is the child's descriptor, which is its standard input.
			cmd.Stdin = tty
			cmd.SysProcAttr.Setctty = true
		}
		out, err := cmd.CombinedOutput()
		if want := fmt.Sprintf("terminal=%v\n", terminal); err != nil || !strings.Contains(string(out), want) {
			t.Errorf("err = %v, output = %q, want %q", err, out, want)
		}
	}
}
