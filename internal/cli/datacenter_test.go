package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMI2080/zspr/internal/auth"
	"github.com/AMI2080/zspr/internal/credstore"
)

// regions are the fake servers of two data centers. Accounts are in "eu", and
// each server records its requests.
type regions struct {
	settings settings
	env      map[string]string
	requests []string
}

func newRegions(t *testing.T) (r *regions, clientFile string) {
	t.Helper()
	r = &regions{env: map[string]string{}}
	serve := func(name string, answers map[string]string) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			r.requests = append(r.requests, name+" "+req.URL.Path)
			answer, ok := answers[req.URL.Path]
			if !ok {
				t.Errorf("%s received %s", name, req.URL.Path)
			}
			fmt.Fprint(w, strings.ReplaceAll(answer, "HOST", "http://"+req.Host))
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	const start = `{"device_code":"secret-device","user_code":"ABCD","verification_url":"HOST/device"}`
	r.settings, clientFile = loginSettings(t, "")
	r.settings.getenv = func(name string) string { return r.env[name] }
	r.settings.sleep = func(context.Context, time.Duration) error { return nil }
	r.settings.openBrowser = func(string) error { return nil }
	r.settings.dataCenters = auth.DataCenters{
		{Code: "sa", Name: "Saudi Arabia", API: serve("sa-api", map[string]string{"/x": "sa"}), Accounts: serve("sa", map[string]string{
			"/oauth/v3/device/code":  start,
			"/oauth/v3/device/token": `{"error":"other_dc","user_location":"eu"}`,
		})},
		{Code: "eu", Name: "Europe", API: serve("eu-api", map[string]string{"/x": "eu", "/zsapi/teams/": "{}"}), Accounts: serve("eu", map[string]string{
			"/oauth/v3/device/code":  start,
			"/oauth/v3/device/token": `{"access_token":"secret-access","refresh_token":"secret-refresh","expires_in":3600}`,
			"/oauth/v2/token":        `{"access_token":"secret-new","expires_in":3600}`,
			"/oauth/v2/revoke/token": `{"status":"success"}`,
		})},
	}
	return r, clientFile
}

// run requires success and exactly these requests, and returns stdout.
func (r *regions) run(t *testing.T, want []string, args ...string) string {
	t.Helper()
	r.requests = nil
	code, stdout, stderr := runWith(t.Context(), r.settings, args...)
	if code != exitOK {
		t.Errorf("%v: exit code = %d, stderr = %q", args, code, stderr)
	}
	if !reflect.DeepEqual(r.requests, want) {
		t.Errorf("%v: requests = %q, want %q", args, r.requests, want)
	}
	return stdout
}

func TestAccountInOtherDataCenter(t *testing.T) {
	r, clientFile := newRegions(t)
	r.run(t, []string{"sa /oauth/v3/device/code", "sa /oauth/v3/device/token", "eu /oauth/v3/device/token"},
		"auth", "login", "--client-file", clientFile)
	if got := r.run(t, []string{"eu-api /x"}, "api", "x"); got != "eu" {
		t.Errorf("stdout = %q", got)
	}
	checkOutput(t, "stdout", r.run(t, nil, "api", "x", "--dry-run"), r.settings.dataCenters[1].API+"/x")
	checkOutput(t, "stdout", r.run(t, []string{"eu-api /zsapi/teams/"}, "auth", "status"), "Data center:   Europe (eu)\n")

	r.settings.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	r.run(t, []string{"eu /oauth/v2/token", "eu-api /x"}, "api", "x")
	if tokens, err := credstore.Keyring().Tokens(); err != nil || tokens.DataCenter != "eu" {
		t.Errorf("data center after the refresh = %q, %v", tokens.DataCenter, err)
	}

	r.run(t, []string{"eu /oauth/v2/revoke/token"}, "auth", "logout")
	// The next sign-in starts where the client is registered, not where the account is.
	r.run(t, []string{"sa /oauth/v3/device/code", "sa /oauth/v3/device/token", "eu /oauth/v3/device/token"}, "auth", "login")
}

func TestClientInOtherDataCenter(t *testing.T) {
	r, clientFile := newRegions(t)
	write := func(dataCenter string) {
		content := fmt.Sprintf(`{"client_id":"id","client_secret":"secret-client","data_center":%q}`, dataCenter)
		if err := os.WriteFile(clientFile, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("eu")
	want := []string{"eu /oauth/v3/device/code", "eu /oauth/v3/device/token"}
	r.run(t, want, "auth", "login", "--client-file", clientFile)
	r.run(t, want, "auth", "login") // It is remembered.

	write("mars")
	code, _, stderr := runWith(t.Context(), r.settings, "auth", "login", "--client-file", clientFile)
	if code != exitUsage {
		t.Errorf("exit code = %d, want %d", code, exitUsage)
	}
	checkOutput(t, "stderr", stderr, "data_center: unknown data center: use one of sa, eu")
}

func TestDataCenterVariable(t *testing.T) {
	r, _ := newRegions(t)
	r.env["ZSPR_ACCESS_TOKEN"] = "secret-access"
	r.run(t, []string{"sa-api /x"}, "api", "x")
	r.env["ZSPR_DATA_CENTER"] = "eu"
	r.run(t, []string{"eu-api /x"}, "api", "x")

	r.env = map[string]string{"ZSPR_DATA_CENTER": "eu", "ZSPR_CLIENT_ID": "id", "ZSPR_CLIENT_SECRET": "secret-client", "ZSPR_REFRESH_TOKEN": "secret-refresh"}
	r.run(t, []string{"eu /oauth/v2/token", "eu-api /x"}, "api", "x")

	r.env["ZSPR_DATA_CENTER"] = "mars"
	code, _, stderr := runWith(t.Context(), r.settings, "api", "x")
	if code != exitUsage {
		t.Errorf("exit code = %d, want %d", code, exitUsage)
	}
	checkOutput(t, "stderr", stderr, "ZSPR_DATA_CENTER: unknown data center")
}

func TestStoredDataCenter(t *testing.T) {
	r, _ := newRegions(t)
	save := func(code string) {
		err := credstore.Keyring().SaveTokens(credstore.Tokens{
			RefreshToken: "secret-refresh", AccessToken: "secret-access", Expiry: time.Now().Add(time.Hour), DataCenter: code,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	save("")                         // From before zspr supported other data centers.
	r.env["ZSPR_DATA_CENTER"] = "eu" // Only for the variables.
	r.run(t, []string{"sa-api /x"}, "api", "x")

	save("mars")
	r.requests = nil
	code, _, stderr := runWith(t.Context(), r.settings, "api", "x")
	if code != exitAuth || len(r.requests) != 0 {
		t.Errorf("exit code = %d, requests = %q", code, r.requests)
	}
	checkOutput(t, "stderr", stderr, "does not know the data center")
}

func TestChosenDataCenter(t *testing.T) {
	direct := []string{"eu /oauth/v3/device/code", "eu /oauth/v3/device/token"}
	r, clientFile := newRegions(t)
	r.run(t, direct, "auth", "login", "--client-file", clientFile, "--dc", "eu")
	checkOutput(t, "stdout", r.run(t, []string{"eu-api /zsapi/teams/"}, "auth", "status"), "Data center:   Europe (eu)\n")

	for _, option := range [][]string{{"--data-center", "eu"}, {"--dc", "eu"}, {"-dc", "eu"}, {"-dc=eu"}} {
		r.run(t, direct, append([]string{"auth", "login"}, option...)...)
	}
	for _, answers := range []string{"2\n", "\n9\nEU\r\n", "eu"} {
		r.settings.stdin = strings.NewReader(answers)
		r.run(t, direct, "auth", "login")
	}
	// Without an answer, the sign-in starts where the client is registered.
	r.settings.stdin = strings.NewReader("")
	r.run(t, []string{"sa /oauth/v3/device/code", "sa /oauth/v3/device/token", "eu /oauth/v3/device/token"}, "auth", "login")

	// A wrong option is reported before the question.
	r.settings.stdin = strings.NewReader("2\n")
	code, _, stderr := runWith(t.Context(), r.settings, "auth", "login", "--dc", "mars")
	if code != exitUsage || strings.Contains(stderr, "Which address") {
		t.Errorf("exit code = %d, stderr = %q", code, stderr)
	}
	checkOutput(t, "stderr", stderr, "unknown data center: use one of sa, eu")
}

func TestQuestionCancelled(t *testing.T) {
	r, clientFile := newRegions(t)
	in, out := io.Pipe() // Never answers.
	defer out.Close()
	r.settings.stdin = in
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if code, _, stderr := runWith(ctx, r.settings, "auth", "login", "--client-file", clientFile); code != exitCancelled || len(r.requests) != 0 {
		t.Errorf("exit code = %d, requests = %q, stderr = %q", code, r.requests, stderr)
	}
}

func TestDataCenterQuestion(t *testing.T) {
	var out strings.Builder
	code, err := newPrompter(t.Context(), strings.NewReader("zoho.com\n"), &out).dataCenter(auth.ZohoDataCenters)
	if code != "us" || err != nil {
		t.Errorf("code = %q, error = %v", code, err)
	}
	checkOutput(t, "question", out.String(), "   1. zoho.com       United States\n")
	checkOutput(t, "question", out.String(), "  10. zoho.sg        Singapore\n")
}

func TestPermissionQuestions(t *testing.T) {
	const more = "Do you need more permissions? [y/N] "
	const details = "Tests and objectives"
	tests := []struct {
		name    string
		answers string
		want    auth.Permissions
		details bool
	}{
		{"default", "\n", auth.Permissions{}, false},
		{"no", "No\n", auth.Permissions{}, false},
		{"no input", "", auth.Permissions{}, false},
		{"tests only", "y\ny\n\nn\n", auth.Permissions{Tests: true}, true},
		{"everything", "Y\r\nyes\r\ny\r\ny", auth.Permissions{Tests: true, Other: true, Delete: true}, true},
		{"unclear answer", "maybe\ny\nn\n?\nn\ny\n", auth.Permissions{Delete: true}, true},
		{"input ends early", "y\ny\n", auth.Permissions{Tests: true}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			got, err := newPrompter(t.Context(), strings.NewReader(tt.answers), &out).permissions()
			if got != tt.want || err != nil {
				t.Errorf("permissions = %+v, %v; want %+v", got, err, tt.want)
			}
			checkOutput(t, "questions", out.String(), more)
			if strings.Contains(out.String(), details) != tt.details {
				t.Errorf("questions = %q", out.String())
			}
		})
	}
}

func TestChosenPermissions(t *testing.T) {
	r, clientFile := newRegions(t)
	scopes := func(answers string, args ...string) []string {
		t.Helper()
		r.settings.stdin = strings.NewReader(answers)
		r.run(t, []string{"eu /oauth/v3/device/code", "eu /oauth/v3/device/token"},
			append([]string{"auth", "login", "--client-file", clientFile}, args...)...)
		tokens, err := credstore.Keyring().Tokens()
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(tokens.Scopes) // They are stored in another order.
		return tokens.Scopes
	}
	all := auth.AllPermissions.Scopes()
	slices.Sort(all)
	defaults := slices.Sorted(slices.Values(auth.DefaultScopes))
	if got := scopes("2\ny\ny\ny\ny\n"); !reflect.DeepEqual(got, all) {
		t.Errorf("all permissions = %q", got)
	}
	if got := scopes("\n", "-dc", "eu"); !reflect.DeepEqual(got, defaults) {
		t.Errorf("default permissions = %q", got)
	}
	// --all-scopes and --scope replace the questions about permissions.
	if got := scopes("2\nn\n", "--all-scopes"); !reflect.DeepEqual(got, all) {
		t.Errorf("--all-scopes = %q", got)
	}
	if got := scopes("2\ny\ny\ny\ny\n", "--scope", "a.READ"); !reflect.DeepEqual(got, []string{"a.READ"}) {
		t.Errorf("--scope = %q", got)
	}
}
