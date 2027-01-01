package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/testdir"
)

const (
	pending  = `{"error":"authorization_pending"}`
	approved = `{"access_token":"hush-access","refresh_token":"hush-refresh","expires_in":3600}`
)

// loginFixture is a fake accounts server and a clock that only Sleep moves.
// Every secret contains "hush".
type loginFixture struct {
	env     map[string]string
	dir     string
	now     time.Time
	url     string
	opts    LoginOptions
	builtIn credstore.Client
	prompt  strings.Builder

	startStatus int
	start       map[string]any // The reply to the sign-in request.
	startForm   url.Values
	polls       []string // Replies in order, as "body" or "status body". The last one repeats.
	pollTimes   []time.Duration
	sleeps      []time.Duration
	onPoll      func()
	warnings    []string
	opened      []string
}

func newLoginFixture(t *testing.T, polls ...string) *loginFixture {
	t.Helper()
	keyring.MockInit()
	f := &loginFixture{env: map[string]string{}, dir: testdir.New(t), now: testNow, startStatus: 200, polls: polls, onPoll: func() {}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RawQuery != "" {
			t.Errorf("received %s %s", r.Method, r.RequestURI)
		}
		r.ParseForm()
		switch r.URL.Path {
		case "/oauth/v3/device/code":
			f.startForm = r.PostForm
			w.WriteHeader(f.startStatus)
			json.NewEncoder(w).Encode(f.start)
		case "/oauth/v3/device/token":
			want := url.Values{
				"grant_type": {"device_token"}, "client_id": {"id"},
				"client_secret": {"hush-client"}, "code": {"hush-device"},
			}
			if !reflect.DeepEqual(r.PostForm, want) {
				t.Errorf("form = %v, want %v", r.PostForm, want)
			}
			f.onPoll()
			answer := f.polls[min(len(f.pollTimes), len(f.polls)-1)]
			f.pollTimes = append(f.pollTimes, f.now.Sub(testNow))
			status := 200
			if !strings.HasPrefix(answer, "{") {
				fmt.Sscan(answer, &status)
				answer = answer[3:]
			}
			w.WriteHeader(status)
			fmt.Fprint(w, answer)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	f.url = server.URL
	f.env["ZSPR_ACCOUNTS_URL"] = server.URL
	f.start = map[string]any{
		"device_code": "hush-device", "user_code": "ABCD-1234",
		"verification_url":          server.URL + "/device",
		"verification_uri_complete": server.URL + "/device?hush=ABCD-1234",
		"interval":                  10000, "expires_in": 300000,
	}
	file := writeClientFile(t, `{"client_id":"id","client_secret":"hush-client"}`)
	f.opts = LoginOptions{
		ClientFile:  &file,
		Prompt:      &f.prompt,
		OpenBrowser: func(url string) error { f.opened = append(f.opened, url); return nil },
		Sleep: func(ctx context.Context, d time.Duration) error {
			f.sleeps = append(f.sleeps, d)
			f.now = f.now.Add(d)
			return ctx.Err()
		},
	}
	return f
}

func writeClientFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(testdir.New(t), "zspr client.json")
	check(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func (f *loginFixture) newLogin() (*Login, error) {
	return NewLogin(Config{
		Getenv:      func(name string) string { return f.env[name] },
		HTTP:        client.New(5 * time.Second),
		DataCenters: ZohoDataCenters,
		StoreDir:    func() (string, error) { return f.dir, nil },
		Now:         func() time.Time { return f.now },
		Warn:        func(message string) { f.warnings = append(f.warnings, message) },

		BuiltInClient: f.builtIn,
	}, f.opts)
}

// run signs in and checks that no output contains a secret.
func (f *loginFixture) run(ctx context.Context, t *testing.T) (string, error) {
	t.Helper()
	l, err := f.newLogin()
	check(t, err)
	location, err := l.Run(ctx)
	output := fmt.Sprint(f.prompt.String(), f.warnings, err)
	if strings.Contains(output, "hush") {
		t.Errorf("the output contains a secret: %s", output)
	}
	return location, err
}

func expectSignIn(t *testing.T, s *credstore.Store, refreshToken string) credstore.Tokens {
	t.Helper()
	zc, err := s.Client()
	check(t, err)
	tokens, err := s.Tokens()
	check(t, err)
	if zc.ID != "id" || zc.Secret != "hush-client" || tokens.RefreshToken != refreshToken {
		t.Errorf("the sign-in in %s is wrong", s)
	}
	return tokens
}

func expectEmpty(t *testing.T, s *credstore.Store) {
	t.Helper()
	_, clientErr := s.Client()
	_, tokensErr := s.Tokens()
	if !errors.Is(clientErr, credstore.ErrNotFound) || !errors.Is(tokensErr, credstore.ErrNotFound) {
		t.Errorf("%s is not empty: %v, %v", s, clientErr, tokensErr)
	}
}

func TestLogin(t *testing.T) {
	f := newLoginFixture(t, pending, `{"error":"slow_down"}`, "400 "+pending, approved)
	location, err := f.run(t.Context(), t)
	check(t, err)
	if location != credstore.Keyring().String() {
		t.Errorf("location = %q", location)
	}

	wantForm := url.Values{
		"grant_type": {"device_request"}, "client_id": {"id"}, "access_type": {"offline"},
		"prompt": {"consent"}, "scope": {strings.Join(DefaultScopes, ",")},
	}
	if !reflect.DeepEqual(f.startForm, wantForm) {
		t.Errorf("form = %v, want %v", f.startForm, wantForm)
	}
	// The interval is 10000 milliseconds, and slow_down adds 5 seconds.
	wantTimes := []time.Duration{10 * time.Second, 20 * time.Second, 35 * time.Second, 50 * time.Second}
	if !reflect.DeepEqual(f.pollTimes, wantTimes) {
		t.Errorf("polled at %v, want %v", f.pollTimes, wantTimes)
	}

	tokens := expectSignIn(t, credstore.Keyring(), "hush-refresh")
	if want := testNow.Add(50*time.Second + time.Hour); !tokens.Expiry.Equal(want) {
		t.Errorf("expiry = %v, want %v", tokens.Expiry, want)
	}
	if !slices.Equal(tokens.Scopes, DefaultScopes) {
		t.Errorf("scopes = %v", tokens.Scopes)
	}
	for _, want := range []string{f.url + "/device\n", "ABCD-1234", "Waiting"} {
		if !strings.Contains(f.prompt.String(), want) {
			t.Errorf("prompt = %q, want it to contain %q", f.prompt.String(), want)
		}
	}
	if want := []string{f.url + "/device?hush=ABCD-1234"}; !reflect.DeepEqual(f.opened, want) {
		t.Errorf("opened %v, want %v", f.opened, want)
	}
}

func TestLoginScopes(t *testing.T) {
	f := newLoginFixture(t, `{"access_token":"hush-access","refresh_token":"hush-refresh","expires_in":3600,"scope":"a.READ b.READ"}`)
	f.opts.Scopes = []string{"a.READ", "b.READ", "c.READ"}
	_, err := f.run(t.Context(), t)
	check(t, err)
	if got := f.startForm.Get("scope"); got != "a.READ,b.READ,c.READ" {
		t.Errorf("requested scopes = %q", got)
	}
	// The response says what was granted.
	if got := expectSignIn(t, credstore.Keyring(), "hush-refresh").Scopes; !slices.Equal(got, []string{"a.READ", "b.READ"}) {
		t.Errorf("stored scopes = %v", got)
	}
}

func TestLoginPollResults(t *testing.T) {
	tests := []struct {
		name       string
		polls      []string
		wantErr    string // Empty for a successful sign-in.
		wantSignIn bool
	}{
		{"denied", []string{pending, `{"error":"access_denied"}`}, "refused", true},
		{"expired", []string{`400 {"error":"expired"}`}, "expired", true},
		{"other data center", []string{`{"error":"other_dc","user_location":"eu"}`, pending, approved}, "", false},
		{"unnamed data center", []string{`{"error":"other_dc"}`}, "did not say", true},
		{"unsupported data center", []string{`{"error":"other_dc","user_location":"cn"}`}, `("cn")`, true},
		{"secret as data center", []string{`{"error":"other_dc","user_location":"hush-1"}`}, "an unknown error", true},
		{"moved twice", []string{`{"error":"other_dc","user_location":"eu"}`, `{"error":"other_dc","user_location":"in"}`}, "did not say", true},
		{"client not enabled there", []string{`{"error":"other_dc","user_location":"EU"}`, `{"error":"invalid_client"}`}, "Europe data center (invalid_client): enable it", true},
		{"wrong secret", []string{`{"error":"invalid_client_secret"}`}, "--client-file", true},
		{"other error", []string{`{"error":"strange_error"}`}, `"strange_error"`, true},
		{"secret in the error", []string{`{"error":"hush-client"}`}, "an unknown error", true},
		{"expiry by the clock", []string{pending}, "expired", true},
		{"no refresh token", []string{`{"access_token":"hush-access","expires_in":3600}`}, "refresh token", true},
		{"malformed", []string{`{"hush":1}`}, "unexpected response", false},
		{"not found", []string{"404 hush"}, "HTTP 404", false},
		{"recovery from a server error", []string{"503 hush", `500 {"error":"oops"}`, approved}, "", false},
		{"recovery from throttling", []string{"429 ", approved}, "", false},
		{"lasting server error", []string{"503 hush"}, "last problem: the accounts server returned HTTP 503", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLoginFixture(t, tt.polls...)
			_, err := f.run(t.Context(), t)
			if tt.wantErr == "" {
				check(t, err)
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
			var signIn *SignInError
			if errors.As(err, &signIn) != tt.wantSignIn {
				t.Errorf("error type = %T, want a SignInError: %t", err, tt.wantSignIn)
			}
			if f.now.After(testNow.Add(5 * time.Minute)) {
				t.Errorf("waited until %v, after the code expired", f.now)
			}
			expectEmpty(t, credstore.Keyring())
		})
	}
}

func TestLoginRecoversFromLostConnection(t *testing.T) {
	f := newLoginFixture(t, approved)
	polls := 0
	f.onPoll = func() {
		if polls++; polls == 1 {
			panic(http.ErrAbortHandler) // Drops the connection.
		}
	}
	_, err := f.run(t.Context(), t)
	check(t, err)
	expectSignIn(t, credstore.Keyring(), "hush-refresh")
	if polls != 2 {
		t.Errorf("polled %d times, want 2", polls)
	}
}

func TestLoginTimeUnits(t *testing.T) {
	tests := []struct {
		name               string
		interval, expires  any
		wantWait, wantLast time.Duration // The first wait, and when the code expires.
	}{
		{"milliseconds", 7000, 60000, 7 * time.Second, time.Minute},
		{"strings", "7000", "60000", 7 * time.Second, time.Minute},
		{"seconds by mistake", 5, 300, 5 * time.Second, 5 * time.Minute},
		{"missing", nil, nil, 5 * time.Second, 5 * time.Minute},
		{"absurd", int64(1) << 40, -1, 5 * time.Second, 5 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLoginFixture(t, pending)
			f.start["interval"], f.start["expires_in"] = tt.interval, tt.expires
			if _, err := f.run(t.Context(), t); err == nil {
				t.Fatal("the code did not expire")
			}
			if f.sleeps[0] != tt.wantWait || f.now.Sub(testNow) != tt.wantLast {
				t.Errorf("first wait = %v, expiry = %v; want %v, %v", f.sleeps[0], f.now.Sub(testNow), tt.wantWait, tt.wantLast)
			}
		})
	}
}

func TestLoginStartErrors(t *testing.T) {
	const signIn, usage, runtime = "sign-in", "usage", "runtime"
	tests := []struct {
		name     string
		status   int
		start    map[string]any
		want     string
		wantKind string
	}{
		{"client", 200, map[string]any{"error": "invalid_client"}, "administrator", signIn},
		{"scope", 400, map[string]any{"error": "invalid_scope"}, "--scope", usage},
		{"nonexistent scope", 200, map[string]any{"error": "general_error"}, "--scope", usage},
		{"throttled", 429, nil, "wait a few minutes", runtime},
		{"other error", 200, map[string]any{"error": "oops"}, `"oops"`, runtime},
		{"server error", 500, nil, "HTTP 500", runtime},
		{"empty", 200, nil, "unexpected response", runtime},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLoginFixture(t, approved)
			f.startStatus, f.start = tt.status, tt.start
			_, err := f.run(t.Context(), t)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
			kind := runtime
			if target := new(SignInError); errors.As(err, &target) {
				kind = signIn
			}
			if target := new(UsageError); errors.As(err, &target) {
				kind = usage
			}
			if kind != tt.wantKind {
				t.Errorf("error kind = %s, want %s", kind, tt.wantKind)
			}
			if len(f.pollTimes) != 0 {
				t.Error("polled after a failed start")
			}
		})
	}
}

func TestLoginLinks(t *testing.T) {
	server := func(override string) accounts {
		a, err := newAccounts(Config{Getenv: func(string) string { return override }}, DataCenter{Accounts: "https://accounts.zoho.sa"})
		check(t, err)
		return a
	}
	zoho, local := server(""), server("http://127.0.0.1:80")
	tests := []struct {
		server accounts
		link   string
		want   bool
	}{
		{zoho, "https://accounts.zoho.sa/device?code=A&x=%20", true},
		{zoho, "https://accounts.zoho.com/device", true},
		{zoho, "http://accounts.zoho.sa/device", false},
		{zoho, "http://accounts.zoho.com/device", false},
		{zoho, "https://www.zoho.com/device", false},
		{zoho, "https://accounts.zoho.sa.example.com/", false},
		{zoho, "https://accounts.zoho.sa@example.com/", false},
		{zoho, "https://user@accounts.zoho.sa/", false},
		{zoho, "https://accounts.zoho.sa:8443/", false},
		{zoho, "https://accounts.zoho.sa/\"&calc", false},
		{zoho, "https://accounts.zoho.sa/\x1b[2J", false},
		{zoho, "file:///C:/Windows/system32/calc.exe", false},
		{zoho, "--help", false},
		{zoho, "", false},
		{local, "http://127.0.0.1:80/device", true},
		{local, "http://127.0.0.1:81/device", false},
	}
	for _, tt := range tests {
		if got := tt.server.trusts(tt.link); got != tt.want {
			t.Errorf("trusts(%q) = %t, want %t", tt.link, got, tt.want)
		}
	}

	for key, value := range map[string]string{
		"verification_url": "https://example.com/device", "user_code": "A\x1b[2J", "device_code": "",
	} {
		f := newLoginFixture(t, approved)
		f.start[key] = value
		if _, err := f.run(t.Context(), t); err == nil || f.prompt.Len() != 0 || len(f.opened) != 0 {
			t.Errorf("bad %s: error = %v, prompt = %q", key, err, f.prompt.String())
		}
	}
}

func TestLoginWithoutBrowser(t *testing.T) {
	f := newLoginFixture(t, approved)
	f.start["verification_uri_complete"] = "https://example.com/hush"
	_, err := f.run(t.Context(), t)
	check(t, err)
	if len(f.opened) != 0 {
		t.Errorf("opened %v", f.opened)
	}

	f = newLoginFixture(t, approved)
	f.opts.OpenBrowser = nil
	_, err = f.run(t.Context(), t)
	check(t, err)

	f = newLoginFixture(t, approved)
	f.opts.OpenBrowser = func(string) error { return errors.New("no browser") }
	_, err = f.run(t.Context(), t)
	check(t, err)
	if !strings.Contains(f.prompt.String(), "Use the link above") {
		t.Errorf("prompt = %q", f.prompt.String())
	}
}

func TestLoginOptionErrors(t *testing.T) {
	f := newLoginFixture(t, approved)
	for _, scope := range []string{"", "a b", "a,b", "a\n"} {
		f.opts.Scopes = []string{scope}
		if _, err := f.newLogin(); err == nil || !strings.Contains(err.Error(), "invalid scope") {
			t.Errorf("scope %q: error = %v", scope, err)
		}
	}
	f.opts.Scopes = nil

	for _, content := range []string{
		"", "hush", `{"client_id":"hush"}`, `{"client_id":"","client_secret":"hush"}`,
		`{"client_id":"hush","client_secret":"hush hush"}`, `{"client_id":1,"client_secret":"hush"}`, "\xff\xfe{\x00}\x00",
	} {
		path := writeClientFile(t, content)
		f.opts.ClientFile = &path
		if _, err := f.newLogin(); err == nil || !strings.Contains(err.Error(), "invalid client file") || strings.Contains(err.Error(), "hush") {
			t.Errorf("client file %q: error = %v", content, err)
		}
	}

	withMark := writeClientFile(t, "\uFEFF"+`{"client_id":"id","client_secret":"hush-client"}`)
	f.opts.ClientFile = &withMark
	_, err := f.run(t.Context(), t)
	check(t, err)
}

func TestLoginStoredClient(t *testing.T) {
	f := newLoginFixture(t, approved)
	f.opts.ClientFile = nil
	_, err := f.run(t.Context(), t)
	if target := new(SignInError); !errors.As(err, &target) || !strings.Contains(err.Error(), "--client-file") {
		t.Errorf("no client: error = %v", err)
	}

	check(t, credstore.Keyring().SaveClient(credstore.Client{ID: "id", Secret: "hush-client"}))
	_, err = f.run(t.Context(), t)
	check(t, err)
	expectSignIn(t, credstore.Keyring(), "hush-refresh")
}

func TestLoginPicksClient(t *testing.T) {
	// The fake server accepts only this ID and secret, so each other client
	// that is not expected to be used has a different one.
	builtIn := credstore.Client{ID: "id", Secret: "hush-client", BuiltIn: true}
	own := credstore.Client{ID: "id", Secret: "hush-client"}
	old := credstore.Client{ID: "hush-old", Secret: "hush-old", BuiltIn: true}
	otherOwn := credstore.Client{ID: "hush-own", Secret: "hush-own"}
	otherBuiltIn := credstore.Client{ID: "hush-new", Secret: "hush-new", BuiltIn: true}
	none := credstore.Client{}
	tests := []struct {
		name            string
		builtIn, stored credstore.Client
		file, flag      bool
		want            credstore.Client
	}{
		{"first sign-in", builtIn, none, false, false, builtIn},
		{"after an update", builtIn, old, false, false, builtIn},
		{"own client stays", otherBuiltIn, own, false, false, own},
		{"file replaces built-in", otherBuiltIn, otherBuiltIn, true, false, own},
		{"back to built-in", builtIn, otherOwn, false, true, builtIn},
		{"build from source", none, builtIn, false, false, builtIn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLoginFixture(t, approved)
			f.builtIn, f.opts.BuiltInClient = tt.builtIn, tt.flag
			if !tt.file {
				f.opts.ClientFile = nil
			}
			if tt.stored != none {
				check(t, credstore.Keyring().SaveClient(tt.stored))
			}
			_, err := f.run(t.Context(), t)
			check(t, err)
			if got, err := credstore.Keyring().Client(); err != nil || got != tt.want {
				t.Errorf("the wrong client was stored (built in: %t, want %t), error = %v", got.BuiltIn, tt.want.BuiltIn, err)
			}
		})
	}
}

func TestLoginWithoutBuiltInClient(t *testing.T) {
	f := newLoginFixture(t, approved)
	f.opts.ClientFile, f.opts.BuiltInClient = nil, true
	if _, err := f.newLogin(); err == nil || !strings.Contains(err.Error(), "no built-in client") {
		t.Errorf("error = %v", err)
	}
}

func TestLoginRejectedBuiltInClient(t *testing.T) {
	rejected := `{"error":"invalid_client"}`
	for _, atStart := range []bool{true, false} {
		f := newLoginFixture(t, rejected)
		f.builtIn = credstore.Client{ID: "id", Secret: "hush-client", BuiltIn: true}
		f.opts.ClientFile = nil
		if atStart {
			f.start = map[string]any{"error": "invalid_client"}
		}
		_, err := f.run(t.Context(), t)
		expectUpdateMessage(t, err)
	}
}

// expectUpdateMessage requires every way to sign in that does not need the
// rejected client, and none that does.
func expectUpdateMessage(t *testing.T, err error) {
	t.Helper()
	if target := new(SignInError); !errors.As(err, &target) {
		t.Fatalf("error = %v, want a SignInError", err)
	}
	for _, want := range []string{"/releases/latest", "--client-file", "zspr api --help"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "administrator") || strings.Contains(err.Error(), "--built-in-client") {
		t.Errorf("error = %q suggests something that cannot work", err)
	}
}

func TestLoginSwitchesStorage(t *testing.T) {
	f := newLoginFixture(t, approved)
	check(t, credstore.Keyring().SaveClient(credstore.Client{ID: "id", Secret: "hush-client"}))
	check(t, credstore.Keyring().SaveTokens(credstore.Tokens{RefreshToken: "hush-old"}))

	// The client comes from the keyring, and everything moves to the file.
	file := credstore.File(f.dir)
	f.opts.ClientFile = nil
	f.opts.InsecureStorage = true
	location, err := f.run(t.Context(), t)
	check(t, err)
	expectSignIn(t, file, "hush-refresh")
	expectEmpty(t, credstore.Keyring())
	if location != file.String() {
		t.Errorf("location = %q", location)
	}
	if len(f.warnings) != 1 || !strings.Contains(f.warnings[0], "without encryption in "+file.String()) {
		t.Errorf("warnings = %q", f.warnings)
	}

	f.opts.InsecureStorage = false
	_, err = f.run(t.Context(), t)
	check(t, err)
	expectSignIn(t, credstore.Keyring(), "hush-refresh")
	if _, err := os.Stat(file.String()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the credential file remains: %v", err)
	}
}

func TestLoginWithUnavailableKeyring(t *testing.T) {
	f := newLoginFixture(t, approved)
	keyring.MockInitWithError(errors.New("no session bus"))
	t.Cleanup(keyring.MockInit)
	if _, err := f.run(t.Context(), t); !errors.Is(err, credstore.ErrUnavailable) || f.startForm != nil {
		t.Errorf("error = %v, want it before contacting the server", err)
	}

	f.opts.InsecureStorage = true
	_, err := f.run(t.Context(), t)
	check(t, err)
	expectSignIn(t, credstore.File(f.dir), "hush-refresh")
	if len(f.warnings) != 1 {
		t.Errorf("warnings = %q, want only the encryption warning", f.warnings)
	}
}

func TestLoginSaveFailure(t *testing.T) {
	f := newLoginFixture(t, approved)
	f.onPoll = func() { keyring.MockInitWithError(errors.New("locked")) }
	t.Cleanup(keyring.MockInit)
	_, err := f.run(t.Context(), t)
	if target := new(SignInError); errors.As(err, &target) || err == nil || !strings.Contains(err.Error(), "approved but not saved") {
		t.Errorf("error = %v", err)
	}
}

func TestFailedSaveKeepsPreviousSignIn(t *testing.T) {
	// Saving tokens without a refresh token fails after the client was saved.
	newClient, badTokens := credstore.Client{ID: "new", Secret: "new"}, credstore.Tokens{}
	keyring.MockInit()
	dir := testdir.New(t)
	for _, store := range []*credstore.Store{credstore.Keyring(), credstore.File(dir)} {
		check(t, store.SaveClient(credstore.Client{ID: "id", Secret: "hush-client"}))
		check(t, store.SaveTokens(credstore.Tokens{RefreshToken: "hush-old"}))
		if saveSignIn(store, newClient, badTokens) == nil {
			t.Fatal("saved incomplete tokens")
		}
		expectSignIn(t, store, "hush-old")
	}

	// A new file would hide the keyring, so it must not be left behind.
	check(t, credstore.File(dir).Clear())
	if saveSignIn(credstore.File(dir), newClient, badTokens) == nil {
		t.Fatal("saved incomplete tokens")
	}
	store, err := credstore.Open(dir)
	check(t, err)
	if store.String() != credstore.Keyring().String() {
		t.Errorf("%s was left behind", store)
	}
	expectSignIn(t, store, "hush-old")
}

func TestLoginCancelled(t *testing.T) {
	f := newLoginFixture(t, pending)
	ctx, cancel := context.WithCancel(t.Context())
	f.onPoll = cancel
	if _, err := f.run(ctx, t); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	if len(f.sleeps) != 1 {
		t.Errorf("waited %d times, want 1", len(f.sleeps))
	}
}

func TestLoginWarnsAboutEnvironment(t *testing.T) {
	f := newLoginFixture(t, approved)
	f.env["ZSPR_ACCESS_TOKEN"] = "hush"
	f.env["ZSPR_CLIENT_ID"] = "hush"
	_, err := f.run(t.Context(), t)
	check(t, err)
	if len(f.warnings) != 1 || !strings.Contains(f.warnings[0], "ZSPR_ACCESS_TOKEN, ZSPR_CLIENT_ID") {
		t.Errorf("warnings = %q", f.warnings)
	}
}

func TestClientNotEnabledInChosenDataCenter(t *testing.T) {
	f := newLoginFixture(t, approved)
	f.opts.DataCenter = "us"
	f.start = map[string]any{"error": "invalid_client"}
	if _, err := f.run(t.Context(), t); err == nil || !strings.Contains(err.Error(), "United States data center (invalid_client)") {
		t.Errorf("error = %v", err)
	}
}
