package credstore

import (
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

const keyringService = "zspr"

type keyringBackend struct{}

// Keyring returns the store backed by Windows Credential Manager, macOS
// Keychain, or Linux Secret Service.
func Keyring() *Store { return &Store{keyringBackend{}} }

func (keyringBackend) String() string { return "the system credential store" }

func (keyringBackend) get(key string) ([]byte, error) {
	value, err := keyring.Get(keyringService, key)
	return []byte(value), keyringError(err)
}

func (keyringBackend) set(key string, value []byte) error {
	return keyringError(keyring.Set(keyringService, key, string(value)))
}

func (keyringBackend) delete(key string) error {
	err := keyringError(keyring.Delete(keyringService, key))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (b keyringBackend) clear() error {
	return errors.Join(b.delete(tokensKey), b.delete(clientKey))
}

// keyringError translates library errors. Every failure other than a missing
// or oversized entry comes from the system store, and differs by system.
func keyringError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, keyring.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, keyring.ErrSetDataTooBig):
		return errors.New("too large for the system credential store; request fewer scopes")
	default:
		return fmt.Errorf("%w (cause: %w)", ErrUnavailable, err)
	}
}
