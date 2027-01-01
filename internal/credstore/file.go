package credstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

var errDamagedFile = errors.New("the credential file is damaged; sign in again with zspr auth login")

// fileBackend keeps all entries in one JSON file at this path.
//
// The 0700 and 0600 modes limit access to the current user on macOS and Linux.
// Windows ignores them, so there the file relies on the access control list it
// inherits from the user's profile.
type fileBackend string

// File returns the store backed by an unencrypted file in dir.
func File(dir string) *Store {
	return &Store{fileBackend(filepath.Join(dir, "credentials.json"))}
}

func (f fileBackend) String() string { return string(f) }

func (f fileBackend) get(key string) ([]byte, error) {
	entries, err := f.read()
	if err != nil {
		return nil, err
	}
	value, ok := entries[key]
	if !ok {
		return nil, ErrNotFound
	}
	return value, nil
}

func (f fileBackend) set(key string, value []byte) error {
	entries, err := f.readForUpdate()
	if err != nil {
		return err
	}
	entries[key] = value
	return f.write(entries)
}

func (f fileBackend) delete(key string) error {
	entries, err := f.read()
	// Do not create a missing file, because Open would then choose it.
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if errors.Is(err, errDamagedFile) {
		entries, err = map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return err
	}
	delete(entries, key)
	return f.write(entries)
}

func (f fileBackend) clear() error {
	err := retryBusy(func() error { return os.Remove(string(f)) })
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (f fileBackend) read() (map[string]json.RawMessage, error) {
	var data []byte
	err := retryBusy(func() (err error) {
		data, err = os.ReadFile(string(f))
		return err
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(data, &entries) != nil || entries == nil {
		return nil, errDamagedFile
	}
	return entries, nil
}

// readForUpdate starts over when the file is missing or damaged, so that
// signing in again repairs it.
func (f fileBackend) readForUpdate() (map[string]json.RawMessage, error) {
	entries, err := f.read()
	if errors.Is(err, ErrNotFound) || errors.Is(err, errDamagedFile) {
		return map[string]json.RawMessage{}, nil
	}
	return entries, err
}

// write replaces the file in one step, so readers never see a partial file.
func (f fileBackend) write(entries map[string]json.RawMessage) (err error) {
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	dir := filepath.Dir(string(f))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "credentials-*.tmp") // Created with mode 0600.
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()

	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return fmt.Errorf("write the credential file: %w", err)
	}
	return retryBusy(func() error { return os.Rename(tmp.Name(), string(f)) })
}

// retryBusy repeats a file operation that fails only because another process
// is using the file. This happens on Windows, where a file cannot be replaced
// while it is open.
func retryBusy(operation func() error) error {
	const sharingViolation = syscall.Errno(32)
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := operation()
		busy := runtime.GOOS == "windows" &&
			(errors.Is(err, os.ErrPermission) || errors.Is(err, sharingViolation))
		if !busy || time.Now().After(deadline) {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}
