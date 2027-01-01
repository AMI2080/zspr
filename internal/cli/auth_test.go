package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AMI2080/zspr/internal/auth"
	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/testdir"
)

const (
	helperEnv  = "ZSPR_TEST_HELPER_DIR"
	trustedEnv = "ZSPR_TEST_TRUSTED_API"
)

// servers are a fake API and accounts server with a stored sign-in.
type servers struct {
	settings  settings
	store     *credstore.Store
	accounts  string
	apiStatus int
	apiBody   string // Empty echoes the Authorization header.
	onAPI     func()
	apiTokens chan string // The Authorization header of each API request.
	refreshes atomic.Int32
}

func newServers(t *testing.T, accessToken string, expiry time.Time) *servers {
	t.Helper()
	s := &servers{apiStatus: 200, onAPI: func() {}, apiTokens: make(chan string, 20)}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.apiTokens <- strings.TrimPrefix(r.Header.Get("Authorization"), "Zoho-oauthtoken ")
		s.onAPI()
		w.WriteHeader(s.apiStatus)
		if s.apiBody != "" {
			fmt.Fprint(w, s.apiBody)
			return
		}
		fmt.Fprint(w, "echo ", r.Header.Get("Authorization"))
	}))
	t.Cleanup(api.Close)
	accounts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.refreshes.Add(1)
		time.Sleep(50 * time.Millisecond) // Give parallel commands time to collide.
		fmt.Fprint(w, `{"access_token":"new-token","expires_in":3600}`)
	}))
	t.Cleanup(accounts.Close)

	dir := testdir.New(t)
	s.accounts = accounts.URL
	s.settings = testSettings(map[string]string{"ZSPR_ACCOUNTS_URL": accounts.URL})
	s.settings.dataCenters = onlyAPI(api.URL)
	s.settings.storeDir = func() (string, error) { return dir, nil }
	s.store = credstore.File(dir)
	s.save(t, accessToken, expiry)
	if err := s.store.SaveClient(credstore.Client{ID: "id", Secret: "secret"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *servers) save(t *testing.T, accessToken string, expiry time.Time) {
	t.Helper()
	err := s.store.SaveTokens(credstore.Tokens{RefreshToken: "refresh", AccessToken: accessToken, Expiry: expiry})
	if err != nil {
		t.Error(err)
	}
}

func TestStoredSignIn(t *testing.T) {
	s := newServers(t, "old-token", time.Now())
	for range 2 {
		code, stdout, stderr := runWith(context.Background(), s.settings, "api", "x")
		if code != exitOK || stdout != "echo Zoho-oauthtoken new-token" || stderr != "" {
			t.Errorf("exit code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
		}
	}
	if n := s.refreshes.Load(); n != 1 {
		t.Errorf("received %d refreshes, want 1", n)
	}
}

func TestRejectedStoredToken(t *testing.T) {
	later := time.Now().Add(time.Hour)
	for _, replaced := range []bool{false, true} {
		t.Run(fmt.Sprintf("replaced=%t", replaced), func(t *testing.T) {
			s := newServers(t, "stored-token", later)
			s.apiStatus = http.StatusUnauthorized
			want := ""
			if replaced {
				// Another process refreshes while the API rejects this token.
				want = "other-token"
				s.onAPI = func() { s.save(t, want, later) }
			}

			code, stdout, stderr := runWith(context.Background(), s.settings, "api", "x")
			if code != exitAuth || stdout != "" {
				t.Errorf("exit code = %d, stdout = %q", code, stdout)
			}
			checkOutput(t, "stderr", stderr, "echo Zoho-oauthtoken <redacted>")
			checkOutput(t, "stderr", stderr, "Run the command again")
			if len(s.apiTokens) != 1 || s.refreshes.Load() != 0 {
				t.Errorf("received %d API requests and %d refreshes, want 1 and 0", len(s.apiTokens), s.refreshes.Load())
			}
			tokens, err := s.store.Tokens()
			if err != nil || tokens.AccessToken != want || tokens.RefreshToken != "refresh" {
				t.Errorf("the stored tokens are wrong: %v", err)
			}
		})
	}
}

// The bodies and statuses are those of the live API.
func TestStoredTokenAfterZohoErrors(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
		wantToken  string
		wantHint   string
	}{
		{"invalid token", `{"code":7601,"message":"Invalid oauthToken","status":"failed"}`, 400, "", "Run the command again"},
		{"missing scope", `{"code":7601,"message":"Invalid oauthscope","status":"failed"}`, 401, "stored-token", "--scope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServers(t, "stored-token", time.Now().Add(time.Hour))
			s.apiStatus, s.apiBody = tt.status, tt.body
			code, _, stderr := runWith(context.Background(), s.settings, "api", "x")
			if code != exitAuth {
				t.Errorf("exit code = %d, want %d", code, exitAuth)
			}
			checkOutput(t, "stderr", stderr, tt.wantHint)
			if tokens, err := s.store.Tokens(); err != nil || tokens.AccessToken != tt.wantToken {
				t.Errorf("stored token = %q, want %q, error = %v", tokens.AccessToken, tt.wantToken, err)
			}
		})
	}
}

func TestCustomHostGetsNoStoredToken(t *testing.T) {
	s := newServers(t, "stored-token", time.Now().Add(time.Hour))
	custom := s.settings.dataCenters[0].API
	s.settings.dataCenters = auth.ZohoDataCenters
	s.settings.storeDir = func() (string, error) {
		t.Error("the credential store was used")
		return "", errors.New("unexpected")
	}
	env := map[string]string{
		"ZSPR_BASE_URL": custom, "ZSPR_ACCOUNTS_URL": s.accounts,
		"ZSPR_CLIENT_ID": "id", "ZSPR_CLIENT_SECRET": "secret", "ZSPR_REFRESH_TOKEN": "refresh",
	}
	s.settings.getenv = func(name string) string { return env[name] }

	if code, _, stderr := runWith(context.Background(), s.settings, "api", "x"); code != exitOK {
		t.Errorf("exit code = %d, stderr = %q", code, stderr)
	}
	if token := <-s.apiTokens; token != "" || s.refreshes.Load() != 0 {
		t.Errorf("received token %q and %d refreshes, want none", token, s.refreshes.Load())
	}
}

// The preview needs the store only for the data center, so it works without one.
func TestPreviewWithoutStore(t *testing.T) {
	s := newServers(t, "stored-token", time.Now())
	s.settings.storeDir = func() (string, error) {
		return "", errors.New("unexpected")
	}
	code, stdout, stderr := runWith(context.Background(), s.settings, "api", "x", "--dry-run")
	if code != exitOK || stderr != "" {
		t.Errorf("exit code = %d, stderr = %q", code, stderr)
	}
	checkOutput(t, "stdout", stdout, "Authorization: <redacted>\n")
	if len(s.apiTokens) != 0 || s.refreshes.Load() != 0 {
		t.Error("the preview used the network")
	}
}

func TestCredentialExitCodes(t *testing.T) {
	s := newServers(t, "", time.Time{})

	env := map[string]string{"ZSPR_CLIENT_ID": "id"}
	code, _, stderr := run(env, "api", "x", "--dry-run")
	if code != exitUsage {
		t.Errorf("partial variables: exit code = %d, want %d", code, exitUsage)
	}
	checkOutput(t, "stderr", stderr, "ZSPR_CLIENT_SECRET and ZSPR_REFRESH_TOKEN")

	dir, _ := s.settings.storeDir()
	unlock, err := credstore.Lock(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if code, _, _ := runWith(ctx, s.settings, "api", "x"); code != exitCancelled {
		t.Errorf("cancelled lock wait: exit code = %d, want %d", code, exitCancelled)
	}
	unlock()

	if err := s.store.Clear(); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runWith(t.Context(), s.settings, "api", "x")
	if code != exitAuth {
		t.Errorf("not signed in: exit code = %d, want %d", code, exitAuth)
	}
	checkOutput(t, "stderr", stderr, "zspr auth login")

	s.settings.storeDir = func() (string, error) { return "", errors.New("no directory") }
	if code, _, _ := runWith(t.Context(), s.settings, "api", "x"); code != exitRuntime {
		t.Errorf("storage failure: exit code = %d, want %d", code, exitRuntime)
	}
}

// runHelper is one of the parallel processes. It waits for stdin to close, so
// that all of them start the command together.
func runHelper() int {
	s := testSettings(nil)
	s.getenv = os.Getenv
	s.dataCenters = onlyAPI(os.Getenv(trustedEnv))
	s.storeDir = func() (string, error) { return os.Getenv(helperEnv), nil }
	fmt.Println("ready")
	io.Copy(io.Discard, os.Stdin)
	return execute(context.Background(), s, []string{"api", "x"}, os.Stdout, os.Stderr)
}

func TestParallelProcessesRefreshOnce(t *testing.T) {
	s := newServers(t, "old-token", time.Now().Add(time.Minute))
	dir, _ := s.settings.storeDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	const count = 10
	type process struct {
		cmd    *exec.Cmd
		stdin  io.Closer
		stdout *bufio.Reader
		stderr *strings.Builder
	}
	var processes []process
	for range count {
		p := process{cmd: exec.CommandContext(t.Context(), exe), stderr: &strings.Builder{}}
		p.cmd.Env = append(os.Environ(), helperEnv+"="+dir, trustedEnv+"="+s.settings.dataCenters[0].API,
			"ZSPR_ACCOUNTS_URL="+s.accounts, "ZSPR_BASE_URL=", "ZSPR_ACCESS_TOKEN=",
			"ZSPR_CLIENT_ID=", "ZSPR_CLIENT_SECRET=", "ZSPR_REFRESH_TOKEN=")
		p.cmd.Stderr = p.stderr
		stdin, err := p.cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := p.cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := p.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		p.stdin, p.stdout = stdin, bufio.NewReader(stdout)
		processes = append(processes, p)
	}
	for _, p := range processes {
		if line, err := p.stdout.ReadString('\n'); line != "ready\n" {
			t.Fatalf("helper printed %q: %v", line, err)
		}
	}
	for _, p := range processes {
		p.stdin.Close()
	}
	for _, p := range processes {
		out, _ := io.ReadAll(p.stdout)
		if err := p.cmd.Wait(); err != nil || string(out) != "echo Zoho-oauthtoken new-token" {
			t.Errorf("helper: %v, stdout = %q, stderr = %q", err, out, p.stderr)
		}
	}
	if n := s.refreshes.Load(); n != 1 {
		t.Errorf("received %d refreshes, want 1", n)
	}
	if n := len(s.apiTokens); n != count {
		t.Errorf("received %d API requests, want %d", n, count)
	}
}
