package credstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

var (
	testClient = Client{ID: "id-1", Secret: "hush-client"}
	testTokens = Tokens{
		RefreshToken: "hush-refresh",
		AccessToken:  "hush-access",
		Expiry:       time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Scopes:       []string{"ZohoSprints.teams.READ", "ZohoSprints.items.READ"},
	}
)

func TestMain(m *testing.M) {
	// Every test uses the in-memory keyring, never the real one.
	keyring.MockInit()
	if dir := os.Getenv(lockHelperEnv); dir != "" {
		os.Exit(holdLock(dir))
	}
	os.Exit(m.Run())
}

// forEachBackend runs test with an empty store of each kind. corrupt replaces
// the stored data with text.
func forEachBackend(t *testing.T, test func(t *testing.T, s *Store, corrupt func(text string))) {
	t.Run("keyring", func(t *testing.T) {
		keyring.MockInit()
		test(t, Keyring(), func(text string) {
			check(t, keyring.Set(keyringService, clientKey, text))
			check(t, keyring.Set(keyringService, tokensKey, text))
		})
	})
	t.Run("file", func(t *testing.T) {
		s := File(filepath.Join(tempDir(t), "zspr"))
		test(t, s, func(text string) {
			check(t, os.MkdirAll(filepath.Dir(s.String()), 0o700))
			check(t, os.WriteFile(s.String(), []byte(text), 0o600))
		})
	})
}

func TestStore(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *Store, _ func(string)) {
		expectMissing := func() {
			t.Helper()
			_, err := s.Client()
			checkIs(t, err, ErrNotFound)
			_, err = s.Tokens()
			checkIs(t, err, ErrNotFound)
		}

		expectMissing()
		check(t, s.DeleteTokens())
		check(t, s.Clear())

		check(t, s.SaveClient(testClient))
		check(t, s.SaveTokens(testTokens))
		expectStored(t, s, testClient, testTokens)

		newClient := Client{ID: "id-2", Secret: "hush-2"}
		newTokens := Tokens{RefreshToken: "hush-3"}
		check(t, s.SaveClient(newClient))
		check(t, s.SaveTokens(newTokens))
		expectStored(t, s, newClient, newTokens)

		check(t, s.DeleteTokens())
		_, err := s.Tokens()
		checkIs(t, err, ErrNotFound)
		if got, err := s.Client(); err != nil || got != newClient {
			t.Errorf("the client did not survive deleting the tokens: %v", err)
		}

		check(t, s.Clear())
		expectMissing()
	})
}

func TestIncompleteCredentialsAreNotSaved(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *Store, _ func(string)) {
		if s.SaveClient(Client{ID: "id"}) == nil {
			t.Error("saved a client without a secret")
		}
		if s.SaveTokens(Tokens{AccessToken: "a"}) == nil {
			t.Error("saved tokens without a refresh token")
		}
	})
}

func TestDamagedData(t *testing.T) {
	tests := map[string]string{
		"empty":       "",
		"null":        "null",
		"not JSON":    "hush",
		"wrong types": `{"client":"hush","tokens":"hush"}`,
		"incomplete":  `{"client":{},"tokens":{"expiry":"hush"}}`,
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			forEachBackend(t, func(t *testing.T, s *Store, corrupt func(string)) {
				corrupt(text)
				_, clientErr := s.Client()
				_, tokensErr := s.Tokens()
				for _, err := range []error{clientErr, tokensErr} {
					if err == nil || !strings.Contains(err.Error(), "zspr auth login") || strings.Contains(err.Error(), "hush") {
						t.Errorf("error = %v, want guidance without the stored data", err)
					}
				}

				// Signing in again repairs the store.
				check(t, s.SaveClient(testClient))
				check(t, s.SaveTokens(testTokens))
				expectStored(t, s, testClient, testTokens)
			})
		})
	}
}

func TestKeyringErrors(t *testing.T) {
	t.Cleanup(keyring.MockInit)

	cause := errors.New("no session bus")
	keyring.MockInitWithError(cause)
	s := Keyring()
	_, clientErr := s.Client()
	_, tokensErr := s.Tokens()
	for _, err := range []error{
		clientErr, tokensErr, s.SaveClient(testClient), s.SaveTokens(testTokens), s.DeleteTokens(), s.Clear(),
	} {
		checkIs(t, err, ErrUnavailable)
		checkIs(t, err, cause)
		if err != nil && !strings.Contains(err.Error(), "--insecure-storage") {
			t.Errorf("error %q does not mention --insecure-storage", err)
		}
	}

	keyring.MockInitWithError(keyring.ErrSetDataTooBig)
	err := s.SaveTokens(testTokens)
	if err == nil || errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "fewer scopes") {
		t.Errorf("oversized entry: error = %v", err)
	}
}

func TestFormattingHidesSecrets(t *testing.T) {
	values := []any{testClient, &testClient, testTokens, &testTokens, struct{ C Client }{testClient}, []Tokens{testTokens}}
	for _, value := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			got := fmt.Sprintf(verb, value)
			if strings.Contains(got, "hush") || !strings.Contains(got, "<redacted>") {
				t.Errorf("%s of %T = %s", verb, value, got)
			}
		}
	}
}

func TestSwitchBackends(t *testing.T) {
	dir := tempDir(t)
	tests := []struct {
		name     string
		from, to *Store
	}{
		{"keyring to file", Keyring(), File(dir)},
		{"file to keyring", File(dir), Keyring()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keyring.MockInit()
			check(t, File(dir).Clear())
			check(t, tt.from.SaveClient(testClient))
			expectOpen(t, dir, tt.from)

			check(t, tt.to.SaveClient(testClient))
			check(t, tt.to.SaveTokens(testTokens))
			check(t, tt.from.Clear())

			expectOpen(t, dir, tt.to)
			expectStored(t, tt.to, testClient, testTokens)
			_, err := tt.from.Client()
			checkIs(t, err, ErrNotFound)
		})
	}
}

func TestDeleteTokensDoesNotCreateFile(t *testing.T) {
	dir := tempDir(t)
	check(t, File(dir).DeleteTokens())
	expectOpen(t, dir, Keyring())
}

func TestFileModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not use these modes")
	}
	s := File(filepath.Join(tempDir(t), "zspr"))
	check(t, s.SaveClient(testClient))
	for path, want := range map[string]os.FileMode{filepath.Dir(s.String()): 0o700, s.String(): 0o600} {
		info, err := os.Stat(path)
		check(t, err)
		if got := info.Mode().Perm(); got != want {
			t.Errorf("mode of %s = %o, want %o", path, got, want)
		}
	}
}

// Commands read without the lock while another command saves new tokens.
func TestFileReadsDuringWrites(t *testing.T) {
	dir := tempDir(t)
	s := File(dir)
	check(t, s.SaveTokens(testTokens))

	done := make(chan struct{})
	var readers sync.WaitGroup
	for range 8 {
		readers.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				opened, err := Open(dir)
				if err == nil {
					_, err = opened.Tokens()
				}
				if err != nil {
					t.Errorf("read: %v", err)
					return
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
	for range 100 {
		if err := s.SaveTokens(testTokens); err != nil {
			t.Errorf("write: %v", err)
			break
		}
	}
	close(done)
	readers.Wait()

	files, err := os.ReadDir(dir)
	check(t, err)
	if len(files) != 1 {
		t.Errorf("found %d files, want only the credential file", len(files))
	}
}

// tempDir is t.TempDir with a more patient cleanup. On Windows, a virus scanner
// can briefly keep a replaced file in the directory.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "credstore-test-")
	check(t, err)
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for err := os.RemoveAll(dir); err != nil; err = os.RemoveAll(dir) {
			if time.Now().After(deadline) {
				t.Errorf("clean up: %v", err)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	return dir
}

func expectOpen(t *testing.T, dir string, want *Store) {
	t.Helper()
	got, err := Open(dir)
	check(t, err)
	if got.String() != want.String() {
		t.Errorf("Open chose %s, want %s", got, want)
	}
}

// expectStored does not print the values, because formatting hides them.
func expectStored(t *testing.T, s *Store, client Client, tokens Tokens) {
	t.Helper()
	if got, err := s.Client(); err != nil || got != client {
		t.Errorf("the stored client is different: %v", err)
	}
	if got, err := s.Tokens(); err != nil || !reflect.DeepEqual(got, tokens) {
		t.Errorf("the stored tokens are different: %v", err)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func checkIs(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want %v", err, want)
	}
}
