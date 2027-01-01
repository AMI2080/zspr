package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMI2080/zspr/internal/auth"
	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/testdir"
)

// Replies of the live API.
const (
	teamsReply   = `200 {"portals":[{"teamName":"secret-team"}],"status":"success"}`
	invalidToken = `400 {"code":7601,"message":"Invalid oauthToken","status":"failed"}`
	missingScope = `401 {"code":7601,"message":"Invalid oauthscope","status":"failed"}`
	rateLimited  = `400 {"code":7421,"message":"secret-free","status":"failed"}`
)

const refreshed = `200 {"access_token":"secret-new","expires_in":3600}`

// statusFixture is a stored sign-in with fake servers that answer each request
// with the next reply, as "status body". Every secret contains "secret-".
type statusFixture struct {
	settings settings
	env      map[string]string
	store    *credstore.Store
	now      time.Time
	api      []string // The expected replies, in order.
	accounts []string
	tokens   []string // What the API received.
	onAPI    func()
}

func newStatusFixture(t *testing.T) *statusFixture {
	t.Helper()
	f := &statusFixture{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), onAPI: func() {}}
	serve := func(name string, replies *[]string) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if name == "API" {
				if r.Method != http.MethodGet || r.URL.Path != "/zsapi/teams/" {
					t.Errorf("the API received %s %s", r.Method, r.URL.Path)
				}
				f.tokens = append(f.tokens, strings.TrimPrefix(r.Header.Get("Authorization"), "Zoho-oauthtoken "))
				f.onAPI()
			}
			if len(*replies) == 0 {
				t.Errorf("unexpected request to the %s server", name)
				return
			}
			reply := (*replies)[0]
			*replies = (*replies)[1:]
			if reply == "drop" {
				panic(http.ErrAbortHandler)
			}
			var status int
			fmt.Sscan(reply, &status)
			w.WriteHeader(status)
			fmt.Fprint(w, reply[4:])
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	api, accounts := serve("API", &f.api), serve("accounts", &f.accounts)

	dir := testdir.New(t)
	f.env = map[string]string{"ZSPR_ACCOUNTS_URL": accounts}
	f.settings = testSettings(f.env)
	f.settings.dataCenters = onlyAPI(api)
	f.settings.storeDir = func() (string, error) { return dir, nil }
	f.settings.now = func() time.Time { return f.now }
	f.store = credstore.File(dir)
	if err := f.store.SaveClient(credstore.Client{ID: "secret-id", Secret: "secret-client"}); err != nil {
		t.Fatal(err)
	}
	f.save(t, "secret-old", time.Hour)
	return f
}

func (f *statusFixture) save(t *testing.T, accessToken string, expiresIn time.Duration) {
	t.Helper()
	err := f.store.SaveTokens(credstore.Tokens{
		RefreshToken: "secret-refresh", AccessToken: accessToken, Expiry: f.now.Add(expiresIn),
		Scopes: []string{"a.READ", "b\x1b[2J"},
	})
	if err != nil {
		t.Fatal(err)
	}
}

// run checks that no output has a secret and that every reply was used.
func (f *statusFixture) run(ctx context.Context, t *testing.T) (code int, stdout, stderr string) {
	t.Helper()
	code, stdout, stderr = runWith(ctx, f.settings, "auth", "status")
	if output := strings.ReplaceAll(stdout+stderr, "secret-free", ""); strings.Contains(output, "secret-") {
		t.Errorf("the output contains a secret: %q", output)
	}
	if len(f.api)+len(f.accounts) != 0 {
		t.Errorf("unused replies: %q %q", f.api, f.accounts)
	}
	return code, stdout, stderr
}

func (f *statusFixture) expiry(d time.Duration) string {
	return f.now.Add(d).Local().Format("2006-01-02 15:04:05 -07:00")
}

func TestStatusOutput(t *testing.T) {
	f := newStatusFixture(t)
	f.api = []string{teamsReply}
	code, stdout, stderr := f.run(t.Context(), t)
	want := "Status:        signed in; Zoho Sprints accepted the access token\n" +
		"Source:        stored sign-in\n" +
		"Stored in:     " + f.store.String() + "\n" +
		"Data center:   Test (sa)\n" +
		"Scopes:        a.READ\n               \"b\\x1b[2J\"\n" +
		"Access token:  valid until " + f.expiry(time.Hour) + "\n"
	if code != exitOK || stdout != want || stderr != "" {
		t.Errorf("exit code = %d, stdout = %q, want %q, stderr = %q", code, stdout, want, stderr)
	}
}

func TestStatusStoredSignIn(t *testing.T) {
	const signedIn, rejected, unknown = "Status:        signed in;", "Status:        not signed in;", "Status:        unknown;"
	tests := []struct {
		name          string
		expiresIn     time.Duration // Of the stored access token.
		api, accounts []string
		wantTokens    []string
		wantCode      int
		wantStatus    string
		wantToken     string // The end of the output, after which nothing may follow.
		wantStderr    string
	}{
		{"missing scope", time.Hour, []string{missingScope}, nil, []string{"secret-old"}, exitOK, signedIn, "valid until 1h", ""},
		{"expired", -time.Minute, []string{teamsReply}, []string{refreshed}, []string{"secret-new"}, exitOK, signedIn, "valid until 1h", ""},
		{"rejected, then renewed", time.Hour, []string{invalidToken, teamsReply}, []string{refreshed},
			[]string{"secret-old", "secret-new"}, exitOK, signedIn, "valid until 1h", ""},
		{"revoked", time.Hour, []string{invalidToken}, []string{`200 {"error":"invalid_code"}`},
			[]string{"secret-old"}, exitAuth, rejected, "none", "run zspr auth login"},
		{"expired and revoked", -time.Minute, nil, []string{`200 {"error":"invalid_code"}`},
			nil, exitAuth, rejected, "expired at -1m", "run zspr auth login"},
		{"rejected twice", time.Hour, []string{invalidToken, invalidToken}, []string{refreshed},
			[]string{"secret-old", "secret-new"}, exitAuth, rejected, "valid until 1h", "also rejected a new access token"},
		{"rate limit", time.Hour, []string{rateLimited}, nil, []string{"secret-old"}, exitAPI, unknown, "valid until 1h", "rate limit"},
		{"server error", time.Hour, []string{"500 oops"}, nil, []string{"secret-old"}, exitAPI, unknown, "valid until 1h", "500 Internal Server Error"},
		{"offline", time.Hour, []string{"drop"}, nil, []string{"secret-old"}, exitRuntime, unknown, "valid until 1h", "Error:"},
		{"offline while expired", -time.Minute, nil, []string{"503 oops"}, nil, exitRuntime, unknown,
			"expired at -1m; zspr api will renew it automatically", "HTTP 503"},
		{"offline while expiring", time.Minute, nil, []string{"503 oops"}, nil, exitRuntime, unknown,
			"expires at 1m; zspr api will renew it automatically", "HTTP 503"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newStatusFixture(t)
			f.save(t, "secret-old", tt.expiresIn)
			f.api, f.accounts = tt.api, tt.accounts
			code, stdout, stderr := f.run(t.Context(), t)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if !strings.HasPrefix(stdout, tt.wantStatus) {
				t.Errorf("stdout = %q, want it to start with %q", stdout, tt.wantStatus)
			}
			want := strings.NewReplacer("-1m", f.expiry(-time.Minute), "1m", f.expiry(time.Minute), "1h", f.expiry(time.Hour)).Replace(tt.wantToken)
			if !strings.HasSuffix(stdout, "Access token:  "+want+"\n") {
				t.Errorf("stdout = %q, want it to end with %q", stdout, want)
			}
			checkOutput(t, "stderr", stderr, tt.wantStderr)
			if !slices.Equal(f.tokens, tt.wantTokens) {
				t.Errorf("the API received %q, want %q", f.tokens, tt.wantTokens)
			}
			if tokens, err := f.store.Tokens(); err != nil || tokens.RefreshToken != "secret-refresh" {
				t.Errorf("the stored sign-in was lost: %v", err)
			}
		})
	}
}

func TestStatusOfVariables(t *testing.T) {
	f := newStatusFixture(t)
	f.env["ZSPR_ACCESS_TOKEN"] = "secret-env"
	f.api = []string{teamsReply}
	code, stdout, _ := f.run(t.Context(), t)
	if code != exitOK || !strings.HasSuffix(stdout, "Source:        ZSPR_ACCESS_TOKEN\nData center:   Test (sa)\nScopes:        unknown\nAccess token:  expiry unknown\n") {
		t.Errorf("exit code = %d, stdout = %q", code, stdout)
	}
	// A rejected variable is not retried, and the stored sign-in stays as it is.
	f.api = []string{invalidToken}
	code, stdout, stderr := f.run(t.Context(), t)
	if code != exitAuth || !strings.HasPrefix(stdout, "Status:        not signed in;") {
		t.Errorf("exit code = %d, stdout = %q", code, stdout)
	}
	checkOutput(t, "stderr", stderr, "Set a new one in ZSPR_ACCESS_TOKEN")
	if tokens, err := f.store.Tokens(); err != nil || tokens.AccessToken != "secret-old" {
		t.Errorf("the stored tokens changed: %v", err)
	}

	// A custom address gets only that variable, and is named in the result.
	f.env["ZSPR_BASE_URL"] = f.settings.dataCenters[0].API
	custom := f.settings.dataCenters[0].API
	f.settings.dataCenters = auth.ZohoDataCenters
	f.api = []string{teamsReply}
	_, stdout, _ = f.run(t.Context(), t)
	checkOutput(t, "stdout", stdout, "signed in; "+custom+" accepted")
	delete(f.env, "ZSPR_ACCESS_TOKEN")
	code, stdout, stderr = f.run(t.Context(), t)
	if code != exitAuth || stdout != "" {
		t.Errorf("custom address: exit code = %d, stdout = %q", code, stdout)
	}
	checkOutput(t, "stderr", stderr, "set ZSPR_ACCESS_TOKEN")

	f = newStatusFixture(t)
	f.env["ZSPR_CLIENT_ID"], f.env["ZSPR_CLIENT_SECRET"], f.env["ZSPR_REFRESH_TOKEN"] = "secret-id", "secret-client", "secret-refresh"
	f.accounts, f.api = []string{refreshed}, []string{teamsReply}
	code, stdout, _ = f.run(t.Context(), t)
	if code != exitOK || !strings.HasSuffix(stdout, "ZSPR_REFRESH_TOKEN\nData center:   Test (sa)\nScopes:        unknown\nAccess token:  expiry unknown; each command gets a new one\n") {
		t.Errorf("refresh variables: exit code = %d, stdout = %q", code, stdout)
	}
}

func TestStatusWithoutRequest(t *testing.T) {
	tests := []struct {
		name       string
		change     func(f *statusFixture)
		wantCode   int
		wantStderr string
	}{
		{"not signed in", func(f *statusFixture) { f.store.DeleteTokens() }, exitAuth, "not signed in: run zspr auth login"},
		{"incomplete variables", func(f *statusFixture) { f.env["ZSPR_CLIENT_ID"] = "secret-id" }, exitUsage, "ZSPR_REFRESH_TOKEN"},
		{"invalid variable", func(f *statusFixture) { f.env["ZSPR_ACCESS_TOKEN"] = "secret- x" }, exitUsage, "ZSPR_ACCESS_TOKEN"},
		{"storage failure", func(f *statusFixture) {
			f.settings.storeDir = func() (string, error) { return "", errors.New("no directory") }
		}, exitRuntime, "no directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newStatusFixture(t) // Any request would be unexpected.
			tt.change(f)
			code, stdout, stderr := f.run(t.Context(), t)
			if code != tt.wantCode || stdout != "" {
				t.Errorf("exit code = %d, want %d; stdout = %q", code, tt.wantCode, stdout)
			}
			checkOutput(t, "stderr", stderr, tt.wantStderr)
		})
	}
}

func TestStatusCancelled(t *testing.T) {
	f := newStatusFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.api = []string{teamsReply}
	f.onAPI = func() {
		cancel()
		time.Sleep(50 * time.Millisecond) // The client must notice before the reply.
	}
	code, stdout, stderr := runWith(ctx, f.settings, "auth", "status")
	if code != exitCancelled || stdout != "" {
		t.Errorf("exit code = %d, stdout = %q", code, stdout)
	}
	checkOutput(t, "stderr", stderr, "Error: cancelled\n")
}

func TestDescribeToken(t *testing.T) {
	if got, want := describeToken(auth.Status{}, time.Now(), true), "none; zspr api will get one automatically"; got != want {
		t.Errorf("describeToken = %q, want %q", got, want)
	}
}
