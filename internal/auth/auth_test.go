package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/request"
	"github.com/AMI2080/zspr/internal/testdir"
)

func TestMain(m *testing.M) {
	// Tests use the in-memory keyring and can connect only to this machine.
	keyring.MockInit()
	transport := http.DefaultTransport.(*http.Transport)
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); !request.IsLoopbackHost(host) {
			return nil, fmt.Errorf("test tried to reach %s", addr)
		}
		return new(net.Dialer).DialContext(ctx, network, addr)
	}
	os.Exit(m.Run())
}

const success = `{"access_token":"new-access","expires_in":3600,"token_type":"Bearer"}`

var testNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// fixture is a stored sign-in with an expired access token, and a fake accounts
// server that counts refreshes.
type fixture struct {
	env       map[string]string
	dir       string
	status    int
	response  string
	onRefresh func()
	refreshes atomic.Int32
	builtIn   credstore.Client
	warnings  []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	keyring.MockInit()
	f := &fixture{dir: testdir.New(t), status: 200, response: success, onRefresh: func() {}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.refreshes.Add(1)
		if r.Method != http.MethodPost || r.RequestURI != "/oauth/v2/token" {
			t.Errorf("received %s %s", r.Method, r.RequestURI)
		}
		r.ParseForm()
		want := url.Values{
			"grant_type": {"refresh_token"}, "client_id": {"id"},
			"client_secret": {"hush-client"}, "refresh_token": {"hush-refresh"},
		}
		if !reflect.DeepEqual(r.PostForm, want) {
			t.Errorf("form = %v, want %v", r.PostForm, want)
		}
		f.onRefresh()
		w.WriteHeader(f.status)
		w.Write([]byte(f.response))
	}))
	t.Cleanup(server.Close)
	f.env = map[string]string{"ZSPR_ACCOUNTS_URL": server.URL}

	check(t, credstore.Keyring().SaveClient(credstore.Client{ID: "id", Secret: "hush-client"}))
	f.save(t, "hush-old", testNow)
	return f
}

func (f *fixture) save(t *testing.T, accessToken string, expiry time.Time) {
	t.Helper()
	check(t, credstore.Keyring().SaveTokens(credstore.Tokens{
		RefreshToken: "hush-refresh", AccessToken: accessToken, Expiry: expiry, Scopes: []string{"s"},
	}))
}

// useEnv supplies the refresh token through the environment.
func (f *fixture) useEnv() {
	f.env["ZSPR_CLIENT_ID"] = "id"
	f.env["ZSPR_CLIENT_SECRET"] = "hush-client\n"
	f.env["ZSPR_REFRESH_TOKEN"] = "hush-refresh"
}

func (f *fixture) choose(t *testing.T) *Credentials {
	t.Helper()
	c, err := Choose(Config{
		Getenv:      func(name string) string { return f.env[name] },
		HTTP:        client.New(5 * time.Second),
		DataCenters: ZohoDataCenters,
		StoreDir:    func() (string, error) { return f.dir, nil },
		Now:         func() time.Time { return testNow },
		Warn:        func(message string) { f.warnings = append(f.warnings, message) },

		BuiltInClient: f.builtIn,
	}, true)
	check(t, err)
	return c
}

func (f *fixture) expectRefreshes(t *testing.T, want int32) {
	t.Helper()
	if got := f.refreshes.Load(); got != want {
		t.Errorf("the accounts server received %d refreshes, want %d", got, want)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func storedTokens(t *testing.T) credstore.Tokens {
	t.Helper()
	tokens, err := credstore.Keyring().Tokens()
	check(t, err)
	return tokens
}

func TestChoose(t *testing.T) {
	all := map[string]string{"ZSPR_CLIENT_ID": "i", "ZSPR_CLIENT_SECRET": "hush", "ZSPR_REFRESH_TOKEN": "hush"}
	with := func(base map[string]string, name, value string) map[string]string {
		env := map[string]string{name: value}
		for k, v := range base {
			if k != name {
				env[k] = v
			}
		}
		return env
	}
	tests := []struct {
		name    string
		env     map[string]string
		trusted bool
		want    Source
		wantErr string
	}{
		{"stored", nil, true, StoredSignIn, ""},
		{"access token first", with(all, "ZSPR_ACCESS_TOKEN", "hush"), true, AccessTokenEnv, ""},
		{"access token for another host", with(nil, "ZSPR_ACCESS_TOKEN", "hush"), false, AccessTokenEnv, ""},
		{"blank access token", with(all, "ZSPR_ACCESS_TOKEN", " "), true, RefreshTokenEnv, ""},
		{"refresh token", all, true, RefreshTokenEnv, ""},
		{"refresh token for another host", all, false, NoSource, ""},
		{"stored for another host", nil, false, NoSource, ""},
		{"one missing", with(all, "ZSPR_CLIENT_ID", " "), true, 0, "set ZSPR_CLIENT_ID"},
		{"two missing", with(nil, "ZSPR_CLIENT_ID", "i"), true, 0, "set ZSPR_CLIENT_SECRET and ZSPR_REFRESH_TOKEN"},
		{"loopback accounts server", with(nil, "ZSPR_ACCOUNTS_URL", "http://[::1]:80"), true, StoredSignIn, ""},
		{"other accounts server", with(nil, "ZSPR_ACCOUNTS_URL", "https://accounts.zoho.sa"), true, 0, "loopback"},
		{"invalid accounts server", with(nil, "ZSPR_ACCOUNTS_URL", "localhost"), true, 0, "ZSPR_ACCOUNTS_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The nil StoreDir and HTTP fail the test if Choose uses them.
			c, err := Choose(Config{Getenv: func(name string) string { return tt.env[name] }, DataCenters: ZohoDataCenters}, tt.trusted)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || strings.Contains(err.Error(), "hush") {
					t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			check(t, err)
			if c.Source != tt.want {
				t.Errorf("source = %v, want %v", c.Source, tt.want)
			}
		})
	}
}

func TestStoredTokenExpiry(t *testing.T) {
	tests := []struct {
		name   string
		token  string
		expiry time.Time
		want   string
	}{
		{"more than 5 minutes left", "hush-old", testNow.Add(5*time.Minute + time.Second), "hush-old"},
		{"5 minutes left", "hush-old", testNow.Add(5 * time.Minute), "new-access"},
		{"expired", "hush-old", testNow.Add(-time.Hour), "new-access"},
		{"no access token", "", time.Time{}, "new-access"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.save(t, tt.token, tt.expiry)
			got, err := f.choose(t).Token(t.Context())
			check(t, err)
			if got != tt.want {
				t.Errorf("token = %q, want %q", got, tt.want)
			}
			if tt.want == "hush-old" {
				f.expectRefreshes(t, 0)
				return
			}
			f.expectRefreshes(t, 1)
			want := credstore.Tokens{
				RefreshToken: "hush-refresh", AccessToken: "new-access",
				Expiry: testNow.Add(time.Hour), Scopes: []string{"s"},
			}
			if !reflect.DeepEqual(storedTokens(t), want) {
				t.Error("the new token was not stored correctly")
			}
		})
	}
}

func TestReplacedRefreshTokenIsKept(t *testing.T) {
	f := newFixture(t)
	f.response = `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`
	_, err := f.choose(t).Token(t.Context())
	check(t, err)
	if storedTokens(t).RefreshToken != "new-refresh" {
		t.Error("the new refresh token was not stored")
	}
}

func TestEnvRefreshStoresNothing(t *testing.T) {
	f := newFixture(t)
	f.useEnv()
	c := f.choose(t)
	c.cfg.StoreDir = nil // Using the store would panic.
	got, err := c.Token(t.Context())
	check(t, err)
	if got != "new-access" {
		t.Errorf("token = %q", got)
	}
	if storedTokens(t).AccessToken != "hush-old" {
		t.Error("the stored sign-in changed")
	}
}

func TestRefreshErrors(t *testing.T) {
	const throttled = `{"error":"Access Denied","error_description":"You have made too many requests continuously.","status":"failure"}`
	tests := []struct {
		name       string
		status     int
		response   string
		want       string
		wantEnv    string // When it differs for the environment variables.
		wantSignIn bool
	}{
		{"revoked", 200, `{"error":"invalid_code"}`, "run zspr auth login", "ZSPR_REFRESH_TOKEN", true},
		{"revoked with 400", 400, `{"error":"invalid_code"}`, "run zspr auth login", "ZSPR_REFRESH_TOKEN", true},
		{"client", 200, `{"error":"invalid_client"}`, "administrator", "ZSPR_CLIENT_ID", true},
		{"client secret", 200, `{"error":"invalid_client_secret"}`, "administrator", "ZSPR_CLIENT_SECRET", true},
		{"throttled", 400, throttled, "wait a few minutes", "", false},
		{"throttled by status", 429, "", "wait a few minutes", "", false},
		{"denied", 400, `{"error":"Access Denied"}`, `"Access Denied"`, "", false},
		{"other error", 200, `{"error":"general_error"}`, `"general_error"`, "", false},
		{"error with a secret", 200, `{"error":"bad hush-client"}`, "an unknown error", "", false},
		{"long error", 200, `{"error":"` + strings.Repeat("hush", 20) + `"}`, "an unknown error", "", false},
		{"server error", 503, "hush-client", "HTTP 503", "", false},
		{"redirect", 302, "", "HTTP 302", "", false},
		{"not JSON", 200, "<html>hush-client", "unexpected response", "", false},
		{"no token", 200, `{"expires_in":3600}`, "unexpected response", "", false},
		{"no expiry", 200, `{"access_token":"hush"}`, "unexpected response", "", false},
		{"unsafe token", 200, `{"access_token":"hush\r\nX: 1","expires_in":3600}`, "unexpected response", "", false},
	}
	for _, tt := range tests {
		for _, fromEnv := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/env=%t", tt.name, fromEnv), func(t *testing.T) {
				f := newFixture(t)
				f.status, f.response = tt.status, tt.response
				want := tt.want
				if fromEnv {
					f.useEnv()
					if tt.wantEnv != "" {
						want = tt.wantEnv
					}
				}

				_, err := f.choose(t).Token(t.Context())
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %v, want it to contain %q", err, want)
				}
				if strings.Contains(err.Error(), "hush") {
					t.Errorf("error %q contains a secret", err)
				}
				var signIn *SignInError
				if errors.As(err, &signIn) != tt.wantSignIn {
					t.Errorf("error type = %T, want a SignInError: %t", err, tt.wantSignIn)
				}
				f.expectRefreshes(t, 1)
				if storedTokens(t).RefreshToken != "hush-refresh" {
					t.Error("the stored refresh token changed")
				}
			})
		}
	}
}

func TestStoreErrors(t *testing.T) {
	var signIn *SignInError

	f := newFixture(t)
	check(t, credstore.Keyring().DeleteTokens())
	if _, err := f.choose(t).Token(t.Context()); !errors.As(err, &signIn) {
		t.Errorf("no tokens: error = %v, want a SignInError", err)
	}

	f = newFixture(t)
	check(t, credstore.Keyring().Clear())
	f.save(t, "", time.Time{})
	if _, err := f.choose(t).Token(t.Context()); !errors.As(err, &signIn) {
		t.Errorf("no client: error = %v, want a SignInError", err)
	}

	f = newFixture(t)
	keyring.MockInitWithError(errors.New("no session bus"))
	t.Cleanup(keyring.MockInit)
	if _, err := f.choose(t).Token(t.Context()); !errors.Is(err, credstore.ErrUnavailable) {
		t.Errorf("unavailable store: error = %v", err)
	}
	f.expectRefreshes(t, 0)
}

func TestSaveFailureStillReturnsToken(t *testing.T) {
	f := newFixture(t)
	f.onRefresh = func() { keyring.MockInitWithError(errors.New("locked")) }
	t.Cleanup(keyring.MockInit)
	got, err := f.choose(t).Token(t.Context())
	if err != nil || got != "new-access" {
		t.Errorf("Token() = %q, %v", got, err)
	}
	if len(f.warnings) != 1 || !strings.Contains(f.warnings[0], "this command only") {
		t.Errorf("warnings = %q, want one", f.warnings)
	}
}

func TestLockWait(t *testing.T) {
	f := newFixture(t)
	unlock, err := credstore.Lock(t.Context(), f.dir)
	check(t, err)

	c := f.choose(t)
	c.lockTimeout = 50 * time.Millisecond
	if _, err := c.Token(t.Context()); err == nil || !strings.Contains(err.Error(), "another zspr command") {
		t.Errorf("timeout: error = %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := f.choose(t).Token(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancellation: error = %v", err)
	}

	// The process that held the lock has saved a new token.
	time.AfterFunc(100*time.Millisecond, func() {
		f.save(t, "from-other-process", testNow.Add(time.Hour))
		unlock()
	})
	if got, err := f.choose(t).Token(t.Context()); err != nil || got != "from-other-process" {
		t.Errorf("after the wait: Token() = %q, %v", got, err)
	}
	f.expectRefreshes(t, 0)
}

func TestDiscardToken(t *testing.T) {
	f := newFixture(t)
	c := f.choose(t)

	check(t, c.DiscardToken(t.Context(), "another-token"))
	if storedTokens(t).AccessToken != "hush-old" {
		t.Error("a token that was not rejected was removed")
	}
	check(t, c.DiscardToken(t.Context(), "hush-old"))
	if got := storedTokens(t); got.AccessToken != "" || got.RefreshToken != "hush-refresh" {
		t.Error("want only the access token removed")
	}

	// Signed out in the meantime.
	check(t, credstore.Keyring().DeleteTokens())
	check(t, c.DiscardToken(t.Context(), "hush-old"))
}

func TestRefreshWithRejectedClient(t *testing.T) {
	current := credstore.Client{ID: "id", Secret: "hush-client", BuiltIn: true}
	newer := credstore.Client{ID: "hush-new", Secret: "hush-new", BuiltIn: true}
	own := credstore.Client{ID: "id", Secret: "hush-client"}
	setUp := func(stored, builtIn credstore.Client) *fixture {
		f := newFixture(t)
		f.response = `{"error":"invalid_client"}`
		f.builtIn = builtIn
		check(t, credstore.Keyring().SaveClient(stored))
		return f
	}

	_, err := setUp(current, current).choose(t).Token(t.Context())
	expectUpdateMessage(t, err)
	_, err = setUp(current, credstore.Client{}).choose(t).Token(t.Context())
	expectUpdateMessage(t, err)

	// Another download cannot help a user who has already updated.
	_, err = setUp(current, newer).choose(t).Token(t.Context())
	if err == nil || !strings.HasSuffix(err.Error(), "run zspr auth login") || strings.Contains(err.Error(), "releases") {
		t.Errorf("after an update: error = %v", err)
	}
	_, err = setUp(own, newer).choose(t).Token(t.Context())
	if err == nil || !strings.Contains(err.Error(), "administrator") || !strings.Contains(err.Error(), "--built-in-client") {
		t.Errorf("own client: error = %v", err)
	}

	f := setUp(current, current)
	f.useEnv()
	_, err = f.choose(t).Token(t.Context())
	if err == nil || !strings.Contains(err.Error(), "ZSPR_CLIENT_ID") || strings.Contains(err.Error(), "releases") {
		t.Errorf("environment: error = %v", err)
	}
}

// An update must not break a sign-in that Zoho still accepts.
func TestRefreshKeepsClientOfOlderVersion(t *testing.T) {
	f := newFixture(t) // Its server accepts only the stored client.
	check(t, credstore.Keyring().SaveClient(credstore.Client{ID: "id", Secret: "hush-client", BuiltIn: true}))
	f.builtIn = credstore.Client{ID: "hush-new", Secret: "hush-new", BuiltIn: true}
	got, err := f.choose(t).Token(t.Context())
	check(t, err)
	if got != "new-access" {
		t.Errorf("token = %q", got)
	}
}
