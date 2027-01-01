// Package credstore keeps the Zoho client and tokens in the system credential
// store or, when the user opts in, in a file.
//
// Commands that change credentials must hold Lock, and must call Open after
// acquiring it, because another process may have switched the backend.
package credstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

var (
	// ErrNotFound means that nothing has been saved yet.
	ErrNotFound = errors.New("not found in the credential store")

	// ErrUnavailable means that the system credential store cannot be used.
	ErrUnavailable = errors.New("the system credential store is unavailable; " +
		"to keep credentials in a file instead, run zspr auth login --insecure-storage")
)

// Client is the Zoho client that a sign-in belongs to.
type Client struct {
	ID      string `json:"id"`
	Secret  string `json:"secret"`
	BuiltIn bool   `json:"built_in,omitempty"` // It came with a zspr release, not from the user.

	// DataCenter is the code of the one where the client is registered. Empty
	// means the default one.
	DataCenter string `json:"data_center,omitempty"`
}

// Tokens is the result of a sign-in. AccessToken may be empty.
type Tokens struct {
	RefreshToken string    `json:"refresh_token"`
	AccessToken  string    `json:"access_token"`
	Expiry       time.Time `json:"expiry"` // When AccessToken expires.
	Scopes       ScopeList `json:"scopes"`

	// DataCenter is the code of the one that the account belongs to. Empty means
	// the default one, as in sign-ins from before zspr supported others.
	DataCenter string `json:"data_center,omitempty"`
}

// Format hides the secrets. Unlike String and GoString, it covers every verb.
func (Client) Format(s fmt.State, _ rune) { io.WriteString(s, "Client{<redacted>}") }

// Format hides the secrets. Unlike String and GoString, it covers every verb.
func (Tokens) Format(s fmt.State, _ rune) { io.WriteString(s, "Tokens{<redacted>}") }

func (c Client) complete() bool { return c.ID != "" && c.Secret != "" }
func (t Tokens) complete() bool { return t.RefreshToken != "" }

// The client and tokens are separate entries because Windows limits an entry
// to 2560 bytes, and because the client outlives the tokens.
const (
	clientKey = "client"
	tokensKey = "tokens"
)

// backend stores JSON values by key. get returns ErrNotFound for a missing
// key, while delete and clear ignore one.
type backend interface {
	get(key string) ([]byte, error)
	set(key string, value []byte) error
	delete(key string) error
	clear() error
	String() string
}

// Store reads and writes credentials in one backend.
type Store struct {
	backend backend
}

// DefaultDir returns the current user's directory for the file store and lock.
func DefaultDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the user configuration directory: %w", err)
	}
	return filepath.Join(dir, "zspr"), nil
}

// Open returns the store in use: the file store if its file exists in dir,
// otherwise the system credential store.
//
// Login picks its target with Keyring or File instead. After saving there, it
// must Clear the other store so that no old secrets remain.
func Open(dir string) (*Store, error) {
	file := File(dir)
	err := retryBusy(func() error {
		_, err := os.Stat(file.String())
		return err
	})
	if errors.Is(err, os.ErrNotExist) {
		return Keyring(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("check the credential file: %w", err)
	}
	return file, nil
}

// String describes where the credentials are, for messages to the user.
func (s *Store) String() string { return s.backend.String() }

// Client returns the saved client.
func (s *Store) Client() (Client, error) { return load[Client](s, clientKey) }

// SaveClient replaces the saved client.
func (s *Store) SaveClient(c Client) error { return save(s, clientKey, c) }

// Tokens returns the saved tokens.
func (s *Store) Tokens() (Tokens, error) { return load[Tokens](s, tokensKey) }

// SaveTokens replaces the saved tokens.
func (s *Store) SaveTokens(t Tokens) error { return save(s, tokensKey, t) }

// DeleteTokens removes the tokens, if any, and keeps the client.
func (s *Store) DeleteTokens() error {
	if err := s.backend.delete(tokensKey); err != nil {
		return fmt.Errorf("delete tokens: %w", err)
	}
	return nil
}

// Clear removes the client and the tokens, if any.
func (s *Store) Clear() error {
	if err := s.backend.clear(); err != nil {
		return fmt.Errorf("clear credentials: %w", err)
	}
	return nil
}

type credential interface{ complete() bool }

func load[T credential](s *Store, key string) (T, error) {
	var value, zero T
	data, err := s.backend.get(key)
	if err != nil {
		return zero, fmt.Errorf("load %s: %w", key, err)
	}
	// The JSON error is left out because it can quote the stored data.
	if json.Unmarshal(data, &value) != nil || !value.complete() {
		return zero, fmt.Errorf("load %s: the data in %s is damaged; sign in again with zspr auth login", key, s)
	}
	return value, nil
}

func save[T credential](s *Store, key string, value T) error {
	if !value.complete() {
		return fmt.Errorf("save %s: a required value is empty", key)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("save %s: %w", key, err)
	}
	if err := s.backend.set(key, data); err != nil {
		return fmt.Errorf("save %s: %w", key, err)
	}
	return nil
}
