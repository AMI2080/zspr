// Package testdir provides temporary directories for tests.
package testdir

import (
	"os"
	"testing"
	"time"
)

// New is t.TempDir for tests that replace or delete files. On Windows, another
// program, such as a virus scanner, can keep a deleted file in its directory for
// a moment, so the cleanup tries again. A file that zspr leaves open still fails
// the test.
func New(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "zspr-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		err := os.RemoveAll(dir)
		for err != nil && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			err = os.RemoveAll(dir)
		}
		if err != nil {
			t.Errorf("remove the test directory: %v", err)
		}
	})
	return dir
}
