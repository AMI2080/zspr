package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/testdir"
)

// newLoginServer approves the first poll. It calls started when a sign-in begins.
func newLoginServer(t *testing.T, started func()) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/v3/device/code" {
			fmt.Fprintf(w, `{"device_code":"secret-device","user_code":"ABCD","interval":5000,"expires_in":300000,
				"verification_url":"http://%[1]s/device","verification_uri_complete":"http://%[1]s/device?code=ABCD"}`, r.Host)
			started()
			return
		}
		fmt.Fprint(w, `{"access_token":"secret-access","refresh_token":"secret-refresh","expires_in":3600}`)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func loginSettings(t *testing.T, accounts string) (s settings, clientFile string) {
	t.Helper()
	keyring.MockInit()
	dir := testdir.New(t)
	s = testSettings(map[string]string{"ZSPR_ACCOUNTS_URL": accounts})
	s.storeDir = func() (string, error) { return dir, nil }
	clientFile = filepath.Join(testdir.New(t), "client.json")
	err := os.WriteFile(clientFile, []byte(`{"client_id":"id","client_secret":"secret-client"}`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	return s, clientFile
}

func TestLoginThenAPI(t *testing.T) {
	s, clientFile := loginSettings(t, newLoginServer(t, func() {}))
	var opened string
	s.openBrowser = func(url string) error { opened = url; return nil }
	s.sleep = func(context.Context, time.Duration) error { return nil }
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("Authorization"))
	}))
	defer api.Close()
	s.dataCenters = onlyAPI(api.URL)

	code, stdout, stderr := runWith(t.Context(), s, "auth", "login", "--client-file", clientFile)
	if code != exitOK || stdout != "" || !strings.HasSuffix(opened, "/device?code=ABCD") {
		t.Errorf("exit code = %d, stdout = %q, opened %q", code, stdout, opened)
	}
	checkOutput(t, "stderr", stderr, "Code: ABCD\n")
	checkOutput(t, "stderr", stderr, "Signed in. The credentials are stored in the system credential store.\n")
	if strings.Contains(stderr, "secret-") || strings.Contains(stderr, "?code=") {
		t.Errorf("stderr contains a secret: %q", stderr)
	}

	code, stdout, stderr = runWith(t.Context(), s, "api", "x")
	if code != exitOK || stdout != "Zoho-oauthtoken secret-access" {
		t.Errorf("api: exit code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}

func TestLoginWithBuiltInClient(t *testing.T) {
	s, _ := loginSettings(t, newLoginServer(t, func() {}))
	s.sleep = func(context.Context, time.Duration) error { return nil }
	s.build.ClientID, s.build.ClientSecret = "id", "secret-client"
	code, _, stderr := runWith(t.Context(), s, "auth", "login", "--no-browser")
	if code != exitOK || strings.Contains(stderr, "secret-") {
		t.Errorf("exit code = %d, stderr = %q", code, stderr)
	}
}

func TestBuildClient(t *testing.T) {
	for _, b := range []Build{{}, {ClientID: "id"}, {ClientSecret: "secret"}, {ClientID: "id\n", ClientSecret: "secret"}} {
		if (b.client() != credstore.Client{}) {
			t.Errorf("an incomplete client was accepted from %q", b)
		}
	}
	if got := (Build{ClientID: "id", ClientSecret: "secret"}).client(); got.ID != "id" || got.Secret != "secret" || !got.BuiltIn {
		t.Error("the client does not match the build")
	}
}

func TestLoginCancelledWhileWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, clientFile := loginSettings(t, newLoginServer(t, func() { time.AfterFunc(100*time.Millisecond, cancel) }))
	code, _, stderr := runWith(ctx, s, "auth", "login", "--client-file", clientFile, "--no-browser")
	if code != exitCancelled {
		t.Errorf("exit code = %d, want %d", code, exitCancelled)
	}
	checkOutput(t, "stderr", stderr, "Error: cancelled\n")
}

func TestLoginExitCodes(t *testing.T) {
	invalidScope := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"error":"invalid_scope"}`)
	}))
	defer invalidScope.Close()
	s, clientFile := loginSettings(t, invalidScope.URL)
	tests := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"argument", []string{"extra"}, exitUsage, "unknown command"},
		{"missing client file", []string{"--client-file", clientFile + ".missing"}, exitUsage, "read client file"},
		{"empty client path", []string{"--client-file", ""}, exitUsage, "read client file"},
		{"scope with a comma", []string{"--scope", "a,b"}, exitUsage, `"a,b"`},
		{"scope rejected by Zoho", []string{"--client-file", clientFile, "--scope", "a"}, exitUsage, "--scope"},
		{"no client", nil, exitAuth, "--client-file"},
		{"no built-in client", []string{"--built-in-client"}, exitUsage, "no built-in client"},
		{"two choices of scopes", []string{"--all-scopes", "--scope", "a"}, exitUsage, "all-scopes"},
		{"two clients", []string{"--built-in-client", "--client-file", clientFile}, exitUsage, "built-in-client"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runWith(t.Context(), s, append([]string{"auth", "login"}, tt.args...)...)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
			checkOutput(t, "stdout", stdout, "")
			checkOutput(t, "stderr", stderr, tt.want)
		})
	}
}

func TestBrowserCommand(t *testing.T) {
	const link = "https://example.com/?a=1&b=2"
	for goos, want := range map[string][]string{
		"windows": {"rundll32", "url.dll,FileProtocolHandler", link},
		"darwin":  {"open", link},
		"linux":   {"xdg-open", link},
	} {
		if got := browserCommand(goos, link); !reflect.DeepEqual(got, want) {
			t.Errorf("browserCommand(%s) = %q, want %q", goos, got, want)
		}
	}
}
