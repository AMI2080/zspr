// Package install lets Windows users install zspr by double-clicking it.
package install

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/inconshreveable/mousetrap"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const program = "zspr.exe"

// FromDoubleClick offers to install zspr if it was opened from Explorer without
// arguments. Otherwise handled is false, and the program must run as usual.
func FromDoubleClick(version string, in io.Reader, out io.Writer) (code int, handled bool) {
	if len(os.Args) != 1 || !mousetrap.StartedByExplorer() {
		return 0, false
	}
	input := bufio.NewReader(in)
	if err := installForUser(version, input, out); err != nil {
		fmt.Fprintf(out, "\nError: %v\n", err)
		code = 1
	}
	// The window closes with the program.
	fmt.Fprint(out, "\nPress Enter to close this window.")
	input.ReadString('\n')
	return code, true
}

func installForUser(version string, in *bufio.Reader, out io.Writer) error {
	source, err := os.Executable()
	if err != nil {
		return err
	}
	local, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return err
	}
	t := target{
		dir:    filepath.Join(local, "Programs", "zspr"), // The setup guide uses it too.
		envKey: "Environment",
		notify: notifyEnvironmentChange,
	}
	return t.ask(source, version, in, out)
}

// ask installs the source file if the user agrees.
func (t target) ask(source, version string, in *bufio.Reader, out io.Writer) error {
	fmt.Fprintf(out, "zspr %s is a command-line tool. This window only installs it.\n\n"+
		"It will be copied to this folder, which is added to your PATH:\n  %s\n\n"+
		"Install it for your Windows account? [Y/n] ", version, t.dir)
	answer, err := in.ReadString('\n')
	if err != nil || !accepted(answer) {
		fmt.Fprintln(out, "\nNothing was changed.")
		return nil
	}
	if err := t.install(source); err != nil {
		return err
	}
	fmt.Fprint(out, "\nzspr is installed. To use it, open a new PowerShell window and run:\n\n"+
		"  zspr auth login\n\n"+
		"Setup guide: https://github.com/AMI2080/zspr/blob/main/docs/setup.md\n")
	if other := t.hiddenBy(os.Getenv("PATH")); other != "" {
		fmt.Fprintf(out, "\nWarning: your terminal will run another copy of zspr first. Delete it to use this one:\n  %s\n", other)
	}
	return nil
}

func accepted(answer string) bool {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "", "y", "yes":
		return true
	}
	return false
}

// target is where zspr is installed. Tests replace the registry key, which is
// below HKEY_CURRENT_USER.
type target struct {
	dir    string
	envKey string
	notify func()
}

func (t target) install(source string) error {
	if err := t.copyProgram(source); err != nil {
		return fmt.Errorf("copy zspr: %w", err)
	}
	changed, err := t.addToPath()
	if err != nil {
		return fmt.Errorf("zspr was copied to %s, but that folder could not be added to your PATH: %w", t.dir, err)
	}
	if changed {
		t.notify()
	}
	return nil
}

// copyProgram replaces an older version in one step, so a failure keeps it.
func (t target) copyProgram(source string) (err error) {
	destination := filepath.Join(t.dir, program)
	if sameFile(source, destination) {
		return nil
	}
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.MkdirAll(t.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(t.dir, "zspr-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()
	_, err = io.Copy(tmp, src)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	err = os.Rename(tmp.Name(), destination)
	if errors.Is(err, os.ErrPermission) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return fmt.Errorf("the installed version cannot be replaced: stop any zspr command that is still running, then try again (%w)", err)
	}
	return err
}

func sameFile(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// addToPath adds the folder to the end of the user's PATH. It keeps the type of
// the value and all entries as they are, including variables such as %JAVA_HOME%.
func (t target) addToPath() (changed bool, err error) {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, t.envKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()

	path, kind, err := key.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		path, kind, err = "", registry.EXPAND_SZ, nil
	}
	if err != nil {
		return false, err // Never replace a value that cannot be read.
	}
	if indexOf(t.dir, path) >= 0 {
		return false, nil
	}
	if path != "" && !strings.HasSuffix(path, ";") {
		path += ";"
	}
	path += t.dir
	if kind == registry.EXPAND_SZ {
		return true, key.SetExpandStringValue("Path", path)
	}
	return true, key.SetStringValue("Path", path)
}

// indexOf returns the position of dir in a PATH value, or -1.
func indexOf(dir, path string) int {
	for i, entry := range strings.Split(path, ";") {
		if expanded, err := registry.ExpandString(entry); err == nil {
			entry = expanded
		}
		entry = strings.Trim(strings.TrimSpace(entry), `"`)
		if entry != "" && strings.EqualFold(filepath.Clean(entry), filepath.Clean(dir)) {
			return i
		}
	}
	return -1
}

// hiddenBy returns another copy of zspr that terminals find before this one.
func (t target) hiddenBy(path string) string {
	for _, dir := range filepath.SplitList(path) {
		if indexOf(t.dir, dir) >= 0 {
			return ""
		}
		candidate := filepath.Join(dir, program)
		if info, err := os.Stat(candidate); dir != "" && err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// notifyEnvironmentChange tells Explorer to read the new PATH, so terminals that
// are opened from now on get it. Without it, the user must sign out first.
func notifyEnvironmentChange() {
	const (
		broadcast     = 0xffff
		settingChange = 0x001a
		abortIfHung   = 0x0002
		timeout       = 2000 // Milliseconds for each window.
	)
	name, err := windows.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	if send.Find() == nil {
		send.Call(broadcast, settingChange, 0, uintptr(unsafe.Pointer(name)), abortIfHung, timeout, 0)
	}
}
