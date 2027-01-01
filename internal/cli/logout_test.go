package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/AMI2080/zspr/internal/credstore"
)

func TestStatus(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	expiry := func(d time.Duration) string {
		return now.Add(d).Local().Format("2006-01-02 15:04:05 -07:00")
	}
	signedIn := credstore.Tokens{RefreshToken: "secret-refresh", AccessToken: "secret-access", Expiry: now.Add(time.Hour), Scopes: []string{"a.READ", "b\x1b[2J"}}
	expiring := credstore.Tokens{RefreshToken: "secret-refresh", AccessToken: "secret-access", Expiry: now.Add(time.Minute)}
	refreshVariables := map[string]string{"ZSPR_CLIENT_ID": "secret-id", "ZSPR_CLIENT_SECRET": "secret", "ZSPR_REFRESH_TOKEN": "secret"}
	tests := []struct {
		name       string
		env        map[string]string
		tokens     credstore.Tokens
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"stored", nil, signedIn, exitOK, "Source:        stored sign-in\nStored in:     the system credential store\n" +
			"Scopes:        a.READ\n               \"b\\x1b[2J\"\nAccess token:  valid until " + expiry(time.Hour) + "\n", ""},
		{"expiring", nil, expiring, exitOK, "Scopes:        unknown\nAccess token:  expires " + expiry(time.Minute) + "; the next command refreshes it\n", ""},
		{"no access token", nil, credstore.Tokens{RefreshToken: "secret"}, exitOK, "Access token:  none; the next command gets one\n", ""},
		{"access token variable", map[string]string{"ZSPR_ACCESS_TOKEN": "secret"}, signedIn, exitOK,
			"Source:        ZSPR_ACCESS_TOKEN\nScopes:        unknown\nAccess token:  expiry unknown\n", ""},
		{"refresh variables", refreshVariables, signedIn, exitOK, "ZSPR_REFRESH_TOKEN\nScopes:        unknown\n", ""},
		{"custom API", map[string]string{"ZSPR_BASE_URL": "http://localhost:1"}, signedIn, exitOK, "stored sign-in", "uses only ZSPR_ACCESS_TOKEN"},
		{"default API", map[string]string{"ZSPR_BASE_URL": trustedAPIURL + "/"}, signedIn, exitOK, "stored sign-in", ""},
		{"not signed in", nil, credstore.Tokens{}, exitAuth, "", "zspr auth login"},
		{"incomplete variables", map[string]string{"ZSPR_CLIENT_ID": "secret"}, signedIn, exitUsage, "", "ZSPR_REFRESH_TOKEN"},
		{"invalid access token", map[string]string{"ZSPR_ACCESS_TOKEN": "secret x"}, signedIn, exitUsage, "", "ZSPR_ACCESS_TOKEN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keyring.MockInit()
			if tt.tokens.RefreshToken != "" {
				if err := credstore.Keyring().SaveTokens(tt.tokens); err != nil {
					t.Fatal(err)
				}
			}
			dir := t.TempDir()
			s := testSettings(tt.env)
			s.http = nil // Using the network would panic.
			s.now = func() time.Time { return now }
			s.storeDir = func() (string, error) { return dir, nil }

			code, stdout, stderr := runWith(t.Context(), s, "auth", "status")
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			checkOutput(t, "stdout", stdout, tt.wantStdout)
			checkOutput(t, "stderr", stderr, tt.wantStderr)
			if strings.Contains(stdout+stderr, "secret") {
				t.Errorf("the output contains a secret: %q %q", stdout, stderr)
			}
		})
	}

	s := testSettings(nil)
	s.storeDir = func() (string, error) { return "", errors.New("no directory") }
	if code, _, _ := runWith(t.Context(), s, "auth", "status"); code != exitRuntime {
		t.Errorf("storage failure: exit code = %d, want %d", code, exitRuntime)
	}
}

// useAccounts replaces the accounts server of s.
func (s *servers) useAccounts(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	s.settings.getenv = func(name string) string {
		return map[string]string{"ZSPR_ACCOUNTS_URL": server.URL}[name]
	}
}

func (s *servers) expectNoTokens(t *testing.T) {
	t.Helper()
	if _, err := s.store.Tokens(); !errors.Is(err, credstore.ErrNotFound) {
		t.Errorf("the tokens remain: %v", err)
	}
}

func TestLogoutExitCodes(t *testing.T) {
	s := newServers(t, "secret-access", time.Now().Add(time.Hour))
	status := http.StatusOK
	s.useAccounts(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
	logout := func(ctx context.Context, wantCode int, wantStderr string) {
		t.Helper()
		code, stdout, stderr := runWith(ctx, s.settings, "auth", "logout")
		if code != wantCode || stdout != "" {
			t.Errorf("exit code = %d, want %d; stdout = %q", code, wantCode, stdout)
		}
		checkOutput(t, "stderr", stderr, wantStderr)
		s.expectNoTokens(t)
	}

	logout(t.Context(), exitOK, "Signed out.\n")
	logout(t.Context(), exitOK, "no stored sign-in")

	s.save(t, "secret-access", time.Now())
	status = http.StatusInternalServerError
	logout(t.Context(), exitRuntime, "Connected Apps")

	s.save(t, "secret-access", time.Now())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.useAccounts(t, func(http.ResponseWriter, *http.Request) {
		cancel()
		time.Sleep(50 * time.Millisecond) // The client must notice before the reply.
	})
	logout(ctx, exitCancelled, "Error: cancelled: the tokens were deleted")

	s.settings.getenv = func(name string) string {
		return map[string]string{"ZSPR_ACCOUNTS_URL": "https://example.com"}[name]
	}
	logout(t.Context(), exitUsage, "loopback")
}

// A command that waits for the lock during logout must not bring tokens back.
func TestAPIDuringLogout(t *testing.T) {
	s := newServers(t, "old-token", time.Now())
	apiCode := make(chan int, 1)
	s.useAccounts(t, func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/v2/revoke/token" {
			t.Errorf("unexpected request to %s", r.URL.Path)
			return
		}
		go func() {
			code, _, stderr := runWith(context.Background(), s.settings, "api", "x")
			checkOutput(t, "stderr", stderr, "not signed in")
			apiCode <- code
		}()
		time.Sleep(200 * time.Millisecond) // Let it read the old tokens and wait.
	})

	if code, _, stderr := runWith(t.Context(), s.settings, "auth", "logout"); code != exitOK {
		t.Errorf("logout: exit code = %d, stderr = %q", code, stderr)
	}
	if code := <-apiCode; code != exitAuth {
		t.Errorf("api: exit code = %d, want %d", code, exitAuth)
	}
	s.expectNoTokens(t)
	if len(s.apiTokens) != 0 {
		t.Error("api sent a request")
	}
}

// Logout must also remove the tokens that a running refresh is about to save.
func TestLogoutDuringRefresh(t *testing.T) {
	s := newServers(t, "old-token", time.Now())
	logoutCode := make(chan int, 1)
	s.useAccounts(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/v2/revoke/token" {
			return
		}
		go func() {
			code, _, _ := runWith(context.Background(), s.settings, "auth", "logout")
			logoutCode <- code
		}()
		time.Sleep(200 * time.Millisecond) // Let it wait for the lock.
		fmt.Fprint(w, `{"access_token":"new-token","expires_in":3600}`)
	})

	// The API rejects the revoked token, so this also tries to discard it.
	s.apiStatus = http.StatusUnauthorized
	s.onAPI = func() { logoutCode <- <-logoutCode }
	if code, _, _ := runWith(t.Context(), s.settings, "api", "x"); code != exitAuth {
		t.Errorf("api: exit code = %d, want %d", code, exitAuth)
	}
	if code := <-logoutCode; code != exitOK {
		t.Errorf("logout: exit code = %d, want %d", code, exitOK)
	}
	s.expectNoTokens(t)
}
