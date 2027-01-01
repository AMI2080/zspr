package install

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/AMI2080/zspr/internal/testdir"
)

// newTarget uses a temporary folder and registry key, never the real PATH.
func newTarget(t *testing.T) target {
	t.Helper()
	dir := testdir.New(t)
	tgt := target{
		dir:    filepath.Join(dir, "Programs", "zspr"),
		envKey: `Software\` + filepath.Base(dir),
		notify: func() {},
	}
	t.Cleanup(func() { registry.DeleteKey(registry.CURRENT_USER, tgt.envKey) })
	return tgt
}

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func (t target) key(tb testing.TB) registry.Key {
	tb.Helper()
	key, _, err := registry.CreateKey(registry.CURRENT_USER, t.envKey, registry.ALL_ACCESS)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { key.Close() })
	return key
}

func TestInstallAndUpdate(t *testing.T) {
	tgt := newTarget(t)
	notified := 0
	tgt.notify = func() { notified++ }
	for _, version := range []string{"first", "second"} {
		source := writeFile(t, filepath.Join(testdir.New(t), "download", program), version)
		if err := tgt.install(source); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(tgt.dir, program))
		if err != nil || string(got) != version {
			t.Errorf("installed %q, want %q, error = %v", got, version, err)
		}
	}
	// Opening the installed copy changes nothing.
	if err := tgt.install(filepath.Join(tgt.dir, program)); err != nil {
		t.Fatal(err)
	}
	path, kind, err := tgt.key(t).GetStringValue("Path")
	if err != nil || path != tgt.dir || kind != registry.EXPAND_SZ || notified != 1 {
		t.Errorf("PATH = %q (type %d), %d notifications, error = %v", path, kind, notified, err)
	}
	if files, _ := os.ReadDir(tgt.dir); len(files) != 1 {
		t.Errorf("the folder has %d files, want 1", len(files))
	}
}

func TestInstallOverRunningVersion(t *testing.T) {
	tgt := newTarget(t)
	// Windows does not let a file be replaced while it is open.
	installed := writeFile(t, filepath.Join(tgt.dir, program), "old")
	open, err := os.Open(installed)
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	err = tgt.install(writeFile(t, filepath.Join(testdir.New(t), program), "new"))
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Errorf("error = %v", err)
	}
	if got, _ := os.ReadFile(installed); string(got) != "old" {
		t.Errorf("the old version became %q", got)
	}
	if files, _ := os.ReadDir(tgt.dir); len(files) != 1 {
		t.Errorf("the folder has %d files, want 1", len(files))
	}
}

func TestAddToPath(t *testing.T) {
	t.Setenv("ZSPR_TEST_PARENT", `C:\Parent`)
	tests := []struct {
		name, before, want string
		kind               uint32
	}{
		{"keeps variables", `%USERPROFILE%\bin;C:\Tools`, `%USERPROFILE%\bin;C:\Tools;C:\Parent\zspr`, registry.EXPAND_SZ},
		{"keeps the type", `C:\Tools;`, `C:\Tools;C:\Parent\zspr`, registry.SZ},
		{"empty", "", `C:\Parent\zspr`, registry.SZ},
		{"already there", `C:\Tools;c:\parent\ZSPR\;D:\x`, `C:\Tools;c:\parent\ZSPR\;D:\x`, registry.SZ},
		{"there as a variable", `%ZSPR_TEST_PARENT%\zspr`, `%ZSPR_TEST_PARENT%\zspr`, registry.EXPAND_SZ},
		{"similar folder", `C:\Parent\zspr2`, `C:\Parent\zspr2;C:\Parent\zspr`, registry.SZ},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tgt := newTarget(t)
			tgt.dir = `C:\Parent\zspr`
			key := tgt.key(t)
			set := key.SetStringValue
			if tt.kind == registry.EXPAND_SZ {
				set = key.SetExpandStringValue
			}
			if err := set("Path", tt.before); err != nil {
				t.Fatal(err)
			}
			changed, err := tgt.addToPath()
			if err != nil || changed != (tt.before != tt.want) {
				t.Errorf("changed = %t, error = %v", changed, err)
			}
			got, kind, err := key.GetStringValue("Path")
			if err != nil || got != tt.want || kind != tt.kind {
				t.Errorf("PATH = %q (type %d), want %q (type %d), error = %v", got, kind, tt.want, tt.kind, err)
			}
		})
	}

	t.Run("unreadable", func(t *testing.T) {
		tgt := newTarget(t)
		key := tgt.key(t)
		if err := key.SetDWordValue("Path", 7); err != nil {
			t.Fatal(err)
		}
		if _, err := tgt.addToPath(); err == nil {
			t.Error("replaced a value that is not text")
		}
		if got, _, err := key.GetIntegerValue("Path"); err != nil || got != 7 {
			t.Errorf("the value became %d, error = %v", got, err)
		}
	})
}

func TestHiddenBy(t *testing.T) {
	tgt := newTarget(t)
	empty, other := testdir.New(t), testdir.New(t)
	copyOfZspr := writeFile(t, filepath.Join(other, program), "other")
	join := func(dirs ...string) string { return strings.Join(dirs, ";") }
	for path, want := range map[string]string{
		"": "", join(empty, "", tgt.dir): "", join(tgt.dir, other): "",
		join(empty, other): copyOfZspr, join(other, tgt.dir): copyOfZspr,
	} {
		if got := tgt.hiddenBy(path); got != want {
			t.Errorf("hiddenBy(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestAsk(t *testing.T) {
	for answer, want := range map[string]bool{
		"\r\n": true, "y\n": true, "YES\r\n": true,
		"n\n": false, "No\r\n": false, "what\n": false, "": false,
	} {
		t.Run(answer, func(t *testing.T) {
			t.Setenv("PATH", "")
			tgt := newTarget(t)
			source := writeFile(t, filepath.Join(testdir.New(t), program), "new")
			var out strings.Builder
			if err := tgt.ask(source, "v1", bufio.NewReader(strings.NewReader(answer)), &out); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat(filepath.Join(tgt.dir, program))
			_, _, pathErr := tgt.key(t).GetStringValue("Path")
			if installed := err == nil; installed != want || (pathErr == nil) != want {
				t.Errorf("installed = %t, PATH error = %v, want installed = %t", installed, pathErr, want)
			}
			message := "Nothing was changed"
			if want {
				message = "zspr auth login"
			}
			if !strings.Contains(out.String(), message) {
				t.Errorf("output = %q, want %q in it", out.String(), message)
			}
		})
	}
}

func TestNotFromDoubleClick(t *testing.T) {
	if _, handled := FromDoubleClick("v1", strings.NewReader(""), new(strings.Builder)); handled {
		t.Error("a program that Explorer did not start must run as usual")
	}
}
