package credstore

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

const lockHelperEnv = "ZSPR_TEST_LOCK_DIR"

// holdLock runs in the second process. It holds the lock until it is killed or
// its stdin closes.
func holdLock(dir string) int {
	if _, err := Lock(context.Background(), dir); err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println("locked")
	io.Copy(io.Discard, os.Stdin)
	return 0
}

func TestLock(t *testing.T) {
	dir := tempDir(t)
	unlock, err := Lock(t.Context(), dir)
	check(t, err)

	timeout, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err = Lock(timeout, dir)
	checkIs(t, err, context.DeadlineExceeded)

	canceled, cancel := context.WithCancel(t.Context())
	time.AfterFunc(20*time.Millisecond, cancel)
	_, err = Lock(canceled, dir)
	checkIs(t, err, context.Canceled)

	// A waiting caller gets the lock once it is released.
	time.AfterFunc(20*time.Millisecond, func() { unlock() })
	lockAndUnlock(t, dir)
}

func TestLockAcrossProcesses(t *testing.T) {
	dir := tempDir(t)
	exe, err := os.Executable()
	check(t, err)
	helper := exec.Command(exe)
	helper.Env = append(os.Environ(), lockHelperEnv+"="+dir)
	stdin, err := helper.StdinPipe()
	check(t, err)
	defer stdin.Close()
	stdout, err := helper.StdoutPipe()
	check(t, err)
	check(t, helper.Start())

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if line != "locked\n" {
		helper.Process.Kill()
		helper.Wait()
		t.Fatalf("helper printed %q: %v", line, err)
	}

	timeout, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err = Lock(timeout, dir)
	checkIs(t, err, context.DeadlineExceeded)

	// A killed process must not leave the lock behind.
	check(t, helper.Process.Kill())
	helper.Wait()
	lockAndUnlock(t, dir)
}

func lockAndUnlock(t *testing.T, dir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	unlock, err := Lock(ctx, dir)
	check(t, err)
	check(t, unlock())
}
