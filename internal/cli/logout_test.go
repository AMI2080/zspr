package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AMI2080/zspr/internal/credstore"
)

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
