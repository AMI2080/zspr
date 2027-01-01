package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/testdir"
)

// logoutFixture is a stored sign-in and a fake revocation endpoint. Every secret
// contains "hush".
type logoutFixture struct {
	cfg      Config
	env      map[string]string
	dir      string
	status   int
	response string
	onRevoke func()
	revoked  int
	warnings []string
}

func newLogoutFixture(t *testing.T) *logoutFixture {
	t.Helper()
	keyring.MockInit()
	f := &logoutFixture{dir: testdir.New(t), status: 200, onRevoke: func() {}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.revoked++
		if r.Method != http.MethodPost || r.RequestURI != "/oauth/v2/revoke/token" {
			t.Errorf("received %s %s", r.Method, r.RequestURI)
		}
		if id, secret, _ := r.BasicAuth(); id != "id" || secret != "hush-client" {
			t.Errorf("client = %q, %q", id, secret)
		}
		r.ParseForm()
		if want := (url.Values{"token": {"hush-refresh"}, "token_type": {"refresh_token"}}); !reflect.DeepEqual(r.PostForm, want) {
			t.Errorf("form = %v, want %v", r.PostForm, want)
		}
		f.onRevoke()
		w.WriteHeader(f.status)
		w.Write([]byte(f.response))
	}))
	t.Cleanup(server.Close)
	f.env = map[string]string{"ZSPR_ACCOUNTS_URL": server.URL}
	f.cfg = Config{
		Getenv:      func(name string) string { return f.env[name] },
		HTTP:        client.New(5 * time.Second),
		DataCenters: ZohoDataCenters,
		StoreDir:    func() (string, error) { return f.dir, nil },
		Now:         func() time.Time { return testNow },
		Warn:        func(message string) { f.warnings = append(f.warnings, message) },
	}
	check(t, credstore.Keyring().SaveClient(credstore.Client{ID: "id", Secret: "hush-client"}))
	check(t, credstore.Keyring().SaveTokens(credstore.Tokens{RefreshToken: "hush-refresh", AccessToken: "hush-access"}))
	return f
}

// run signs out and checks that no output contains a secret.
func (f *logoutFixture) run(ctx context.Context, t *testing.T) (bool, error) {
	t.Helper()
	l, err := NewLogout(f.cfg)
	check(t, err)
	signedOut, err := l.Run(ctx)
	output := strings.Join(f.warnings, "\n")
	if err != nil {
		output += err.Error()
	}
	if strings.Contains(output, "hush") {
		t.Errorf("the output contains a secret: %s", output)
	}
	return signedOut, err
}

// expectSignedOut requires the tokens to be gone and the client to remain.
func expectSignedOut(t *testing.T) {
	t.Helper()
	if _, err := credstore.Keyring().Tokens(); !errors.Is(err, credstore.ErrNotFound) {
		t.Errorf("the tokens remain: %v", err)
	}
	if _, err := credstore.Keyring().Client(); err != nil {
		t.Errorf("the client was deleted: %v", err)
	}
}

func (f *logoutFixture) expectActiveWarning(t *testing.T, want bool) {
	t.Helper()
	if got := strings.Contains(strings.Join(f.warnings, "\n"), "Connected Apps"); got != want {
		t.Errorf("warnings = %q, want one about Connected Apps: %t", f.warnings, want)
	}
}

func TestLogoutReplies(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		response string
		wantErr  string // Empty if the token counts as revoked.
	}{
		{"empty", 200, "", ""},
		{"success", 200, `{"status":"success"}`, ""},
		{"already invalid", 400, `{"error":"invalid_code"}`, ""},
		{"already invalid token", 400, `{"error":"invalid_token"}`, ""},
		{"invalid client", 400, `{"error":"invalid_client"}`, `"invalid_client"`},
		{"error with 200", 200, `{"error":"oops"}`, `"oops"`},
		{"unexplained 400", 400, "", "HTTP 400"},
		{"failure status", 200, `{"status":"failure"}`, "unexpected response"},
		{"not JSON", 200, "<html>hush", "unexpected response"},
		{"other success status", 204, "", "unexpected response"},
		{"redirect", 302, "", "HTTP 302"},
		{"server error", 500, "hush", "HTTP 500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLogoutFixture(t)
			f.status, f.response = tt.status, tt.response
			signedOut, err := f.run(t.Context(), t)
			if !signedOut || f.revoked != 1 {
				t.Errorf("signed out = %t, revocations = %d", signedOut, f.revoked)
			}
			if tt.wantErr == "" {
				check(t, err)
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
			}
			f.expectActiveWarning(t, tt.wantErr != "")
			expectSignedOut(t)
		})
	}
}

func TestLogoutWithoutConnection(t *testing.T) {
	f := newLogoutFixture(t)
	f.onRevoke = func() { panic(http.ErrAbortHandler) }
	if _, err := f.run(t.Context(), t); err == nil {
		t.Error("want an error")
	}
	f.expectActiveWarning(t, true)
	expectSignedOut(t)
}

func TestLogoutNotSignedIn(t *testing.T) {
	f := newLogoutFixture(t)
	f.env["ZSPR_ACCESS_TOKEN"] = "hush"
	check(t, credstore.Keyring().DeleteTokens())
	if signedOut, err := f.run(t.Context(), t); signedOut || err != nil || f.revoked != 0 {
		t.Errorf("signed out = %t, error = %v, revocations = %d", signedOut, err, f.revoked)
	}
	if len(f.warnings) != 1 || !strings.Contains(f.warnings[0], "ZSPR_ACCESS_TOKEN") {
		t.Errorf("warnings = %q, want one about the variable", f.warnings)
	}
}

func TestLogoutStoreProblems(t *testing.T) {
	f := newLogoutFixture(t)
	check(t, keyring.Set("zspr", "tokens", "hush"))
	if _, err := f.run(t.Context(), t); err == nil || !strings.Contains(err.Error(), "damaged") || f.revoked != 0 {
		t.Errorf("damaged tokens: error = %v", err)
	}
	f.expectActiveWarning(t, true)
	expectSignedOut(t)

	f = newLogoutFixture(t)
	check(t, credstore.Keyring().Clear())
	check(t, credstore.Keyring().SaveTokens(credstore.Tokens{RefreshToken: "hush-refresh"}))
	if _, err := f.run(t.Context(), t); err == nil || f.revoked != 0 {
		t.Errorf("no client: error = %v", err)
	}
	f.expectActiveWarning(t, true)
	if _, err := credstore.Keyring().Tokens(); !errors.Is(err, credstore.ErrNotFound) {
		t.Errorf("no client: the tokens remain: %v", err)
	}

	f = newLogoutFixture(t)
	t.Cleanup(keyring.MockInit)
	f.onRevoke = func() { keyring.MockInitWithError(errors.New("locked")) }
	if signedOut, err := f.run(t.Context(), t); signedOut || err == nil || !strings.Contains(err.Error(), "still on this computer") {
		t.Errorf("failed deletion: signed out = %t, error = %v", signedOut, err)
	}
	f.expectActiveWarning(t, false)

	// The store is still unavailable.
	if _, err := f.run(t.Context(), t); !errors.Is(err, credstore.ErrUnavailable) || f.revoked != 1 {
		t.Errorf("unavailable store: error = %v", err)
	}
}

func TestLogoutCancelled(t *testing.T) {
	f := newLogoutFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.onRevoke = func() {
		cancel()
		time.Sleep(50 * time.Millisecond) // The client must notice before the reply.
	}
	if _, err := f.run(ctx, t); !errors.Is(err, context.Canceled) {
		t.Errorf("during revocation: error = %v", err)
	}
	f.expectActiveWarning(t, true)
	expectSignedOut(t)

	// A failed deletion matters more than the cancellation.
	f = newLogoutFixture(t)
	t.Cleanup(keyring.MockInit)
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	f.onRevoke = func() {
		keyring.MockInitWithError(errors.New("locked"))
		cancel()
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := f.run(ctx, t); err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "still on this computer") {
		t.Errorf("with a failed deletion: error = %v", err)
	}

	f = newLogoutFixture(t)
	unlock, err := credstore.Lock(t.Context(), f.dir)
	check(t, err)
	defer unlock()
	ctx, cancel = context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := f.run(ctx, t); !errors.Is(err, context.Canceled) || f.revoked != 0 {
		t.Errorf("waiting for the lock: error = %v", err)
	}
	if storedTokens(t).RefreshToken != "hush-refresh" {
		t.Error("waiting for the lock: the tokens changed")
	}
}
