package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/testdir"
)

const fixtureToken = "fixture-token"

func TestAPIPreview(t *testing.T) {
	jsonFile := filepath.Join(testdir.New(t), "my payload.json")
	if err := os.WriteFile(jsonFile, []byte("{ \"name\": \"بوابة\" }"), 0o600); err != nil {
		t.Fatal(err)
	}
	const (
		agent   = "User-Agent: zspr/1.2.3\n"
		base    = "https://sprintsapi.zoho.sa/"
		auth    = "Authorization: <redacted>\n"
		convert = agent + "X-Convert-Response: true\n"
		form    = "Content-Type: application/x-www-form-urlencoded\n"
	)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"GET", []string{"zsapi/teams/"}, "GET " + base + "zsapi/teams/\n" + auth + convert + "\nBody: none\n"},
		{"raw", []string{"x", "--raw"}, "GET " + base + "x\n" + auth + agent + "\nBody: none\n"},
		{"options around fields", []string{"--raw", "x", "b=1,2", "-X", "delete", "a="}, "DELETE " + base + "x?b=1%2C2&a=\n" + auth + agent + "\nBody: none\n"},
		{"existing query", []string{"x/?b=1", "a=2"}, "GET " + base + "x/?b=1&a=2\n" + auth + convert + "\nBody: none\n"},
		{"form", []string{"x", "--form", "name=بوابة العملاء", "-X", "POST", "--form", "ids=1,2"},
			"POST " + base + "x\n" + auth + form + convert + "\nBody: form\nname=بوابة العملاء\nids=1,2\n"},
		{"control characters", []string{"x", "-X", "DELETE", "--form", "a=1\n\x1b[2Jb=2"},
			"DELETE " + base + "x\n" + auth + form + convert + "\nBody: form\na=\"1\\n\\x1b[2Jb=2\"\n"},
		{"JSON", []string{"x", "-X", "POST", "--json-file", jsonFile},
			"POST " + base + "x\n" + auth + "Content-Type: application/json\n" + convert + "\nBody: json\n{ \"name\": \"بوابة\" }\n"},
		{"PATCH", []string{"x", "-X", "PATCH", "--form", "ids=[1]"},
			"PATCH " + base + "x\n" + auth + form + convert + "\nBody: form\nids=[1]\n"},
		{"If-Match", []string{"x", "-X", "PUT", "--if-match", "ea91", "--json-file", jsonFile},
			"PUT " + base + "x\n" + auth + "Content-Type: application/json\nIf-Match: ea91\n" + convert + "\nBody: json\n{ \"name\": \"بوابة\" }\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := run(nil, append([]string{"api", "--dry-run"}, tt.args...)...)
			if code != exitOK || stderr != "" {
				t.Fatalf("exit code = %d, stderr = %q", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("stdout = %q\nwant     %q", stdout, tt.want)
			}
		})
	}

	// The multipart boundary is random, so check this format in parts.
	_, stdout, _ := run(nil, "api", "x", "-X", "POST", "--multipart", "name=a,b", "--multipart", "k=", "--dry-run")
	checkOutput(t, "stdout", stdout, "Content-Type: multipart/form-data; boundary=")
	checkOutput(t, "stdout", stdout, "\nBody: multipart\nname=a,b\nk=\n")
}

func TestAPIPreviewToken(t *testing.T) {
	tests := []struct {
		name       string
		baseURL    string
		token      string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"attached", "", fixtureToken, exitOK, "Authorization: <redacted>\n", ""},
		{"surrounding whitespace", "", " " + fixtureToken + "\r\n", exitOK, "Authorization: <redacted>\n", ""},
		{"inner whitespace", "", fixtureToken + " x", exitUsage, "", "ZSPR_ACCESS_TOKEN"},
		{"plain HTTP", "http://example.com", fixtureToken, exitUsage, "", "plain HTTP"},
		{"plain HTTP without a token", "http://example.com", " ", exitOK, "GET http://example.com/x\n", ""},
		{"loopback HTTP", "http://localhost:1", fixtureToken, exitOK, "Authorization: <redacted>\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ZSPR_BASE_URL": tt.baseURL, "ZSPR_ACCESS_TOKEN": tt.token}
			code, stdout, stderr := run(env, "api", "x", "--dry-run")
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			checkOutput(t, "stdout", stdout, tt.wantStdout)
			checkOutput(t, "stderr", stderr, tt.wantStderr)
			if strings.Contains(stdout+stderr, fixtureToken) {
				t.Errorf("output contains the token: %q %q", stdout, stderr)
			}
			if strings.TrimSpace(tt.token) == "" && strings.Contains(stdout, "Authorization") {
				t.Errorf("stdout = %q, want no Authorization header", stdout)
			}
		})
	}
}

func TestAPIUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"method", []string{"x", "-X", "HEAD"}, "unsupported method"},
		{"endpoint host", []string{"//example.com/x"}, "must not contain a host"},
		{"query field", []string{"x", "name"}, "key=value"},
		{"form on GET", []string{"x", "--form", "a=1"}, "cannot have a body"},
		{"multipart on DELETE", []string{"x", "-X", "DELETE", "--multipart", "a=1"}, "do not support"},
		{"two bodies", []string{"x", "-X", "POST", "--form", "a=1", "--multipart", "b=2"}, "only one"},
		{"empty If-Match", []string{"x", "-X", "PUT", "--if-match", ""}, "--if-match"},
		{"If-Match with a line break", []string{"x", "-X", "PUT", "--if-match", "a\nb"}, "--if-match"},
		{"empty JSON path", []string{"x", "-X", "POST", "--json-file", ""}, "read JSON file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Without --dry-run, validation must still come first.
			code, stdout, stderr := run(nil, append([]string{"api"}, tt.args...)...)
			if code != exitUsage {
				t.Errorf("exit code = %d, want %d", code, exitUsage)
			}
			checkOutput(t, "stdout", stdout, "")
			checkOutput(t, "stderr", stderr, tt.want)
		})
	}

	code, _, stderr := run(map[string]string{"ZSPR_BASE_URL": "https://example.com/api"}, "api", "x", "--dry-run")
	if code != exitUsage {
		t.Errorf("invalid base URL: exit code = %d, want %d", code, exitUsage)
	}
	checkOutput(t, "stderr", stderr, "invalid base URL")
}

func TestAPIPreviewSendsNothing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("received %s %s", r.Method, r.URL)
	}))
	defer server.Close()

	env := map[string]string{"ZSPR_BASE_URL": server.URL, "ZSPR_ACCESS_TOKEN": fixtureToken}
	code, stdout, _ := run(env, "api", "x", "-X", "POST", "--form", "a=1", "--dry-run")
	if code != exitOK {
		t.Errorf("exit code = %d", code)
	}
	checkOutput(t, "stdout", stdout, "POST "+server.URL+"/x\n")
}

func TestAPISend(t *testing.T) {
	const success = "{ \"name\": \"بوابة\" }\r\n\x00\n"
	tests := []struct {
		name       string
		status     int
		body       string
		wantCode   int
		wantStdout string
		wantStderr []string
	}{
		{"success", 200, success, exitOK, success, nil},
		{"failure status in a 200 body", 200, `{"status":"failed"}`, exitOK, `{"status":"failed"}`, nil},
		{"no content", 204, "", exitOK, "", nil},
		{"redirect", 302, "", exitAPI, "", []string{"302 Found", "Location: /next"}},
		{"unauthorized", 401, "bad token", exitAuth, "", []string{"401", "bad token", "ZSPR_ACCESS_TOKEN"}},
		{"invalid token", 400, `{"code":7601,"message":"Invalid oauthToken","status":"failed"}`, exitAuth, "", []string{"400", "expired or invalid"}},
		{"missing token", 400, `{"code":"7700","message":"Given ticket is invalid","status":"failed"}`, exitAuth, "", []string{"400", "expired or invalid"}},
		{"missing scope", 401, `{"code":7601,"message":"Invalid oauthscope","status":"failed"}`, exitAuth, "", []string{"401", "lacks a scope"}},
		{"another bad request", 400, `{"code":7600,"message":"Invalid scope value 7601"}`, exitAPI, "", []string{"400"}},
		{"forbidden", 403, "no", exitAPI, "", []string{"403", "scope"}},
		{"not found", 404, `{"code":17421}`, exitAPI, "", []string{"404 Not Found\n{\"code\":17421}\n"}},
		{"too many requests", 429, "", exitAPI, "", []string{"429", "rate limit"}},
		{"rate limit code", 400, `{"code":"7421"}`, exitAPI, "", []string{"400", "7421", "rate limit"}},
		{"server error", 500, "oops", exitAPI, "", []string{"500", "oops"}},
		{"echoed token", 500, "got " + fixtureToken, exitAPI, "", []string{"got <redacted>"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if got := r.Header.Get("Authorization"); got != "Zoho-oauthtoken "+fixtureToken {
					t.Errorf("Authorization = %q", got)
				}
				if tt.status == http.StatusFound {
					w.Header().Set("Location", "/next")
				}
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body))
			}))
			defer server.Close()

			env := map[string]string{"ZSPR_BASE_URL": server.URL, "ZSPR_ACCESS_TOKEN": fixtureToken}
			code, stdout, stderr := run(env, "api", "x")
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if stdout != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout, tt.wantStdout)
			}
			if len(tt.wantStderr) == 0 {
				checkOutput(t, "stderr", stderr, "")
			}
			for _, want := range tt.wantStderr {
				checkOutput(t, "stderr", stderr, want)
			}
			if strings.Contains(stderr, fixtureToken) {
				t.Errorf("stderr contains the token: %q", stderr)
			}
			if tt.status == http.StatusNotFound && strings.Contains(stderr, "Hint") {
				t.Errorf("stderr = %q, want no hint", stderr)
			}
			if n := requests.Load(); n != 1 {
				t.Errorf("the server received %d requests, want 1", n)
			}
		})
	}
}

func TestAPIVersionMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Method + " " + r.Header.Get("If-Match"); got != "PATCH old" {
			t.Errorf("request = %q", got)
		}
		w.Header().Set("ETag", "new")
		w.WriteHeader(http.StatusPreconditionFailed)
	}))
	defer server.Close()

	env := map[string]string{"ZSPR_BASE_URL": server.URL, "ZSPR_ACCESS_TOKEN": fixtureToken}
	code, stdout, stderr := run(env, "api", "x", "-X", "PATCH", "--if-match", "old")
	if code != exitAPI {
		t.Errorf("exit code = %d, want %d", code, exitAPI)
	}
	checkOutput(t, "stdout", stdout, "")
	checkOutput(t, "stderr", stderr, "412 Precondition Failed\nETag: new\nHint: ")
}

func TestAPIInterruptedRequest(t *testing.T) {
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()
	env := map[string]string{"ZSPR_BASE_URL": server.URL}

	impatient := testSettings(env)
	impatient.http = client.New(100 * time.Millisecond)
	code, stdout, stderr := runWith(context.Background(), impatient, "api", "x")
	if code != exitRuntime {
		t.Errorf("timeout: exit code = %d, want %d", code, exitRuntime)
	}
	checkOutput(t, "stdout", stdout, "")
	checkOutput(t, "stderr", stderr, "timed out")
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	code, stdout, stderr = runWith(ctx, testSettings(env), "api", "x")
	if code != exitCancelled {
		t.Errorf("cancellation: exit code = %d, want %d", code, exitCancelled)
	}
	checkOutput(t, "stdout", stdout, "")
	checkOutput(t, "stderr", stderr, "Error: cancelled\n")
}

func TestAPIConnectionRefused(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	code, _, stderr := run(map[string]string{"ZSPR_BASE_URL": server.URL}, "api", "x")
	if code != exitRuntime {
		t.Errorf("exit code = %d, want %d", code, exitRuntime)
	}
	checkOutput(t, "stderr", stderr, "failed")
}

func TestAPIWithoutToken(t *testing.T) {
	// The .invalid domain never resolves, so a request would fail with exitRuntime.
	code, _, stderr := run(map[string]string{"ZSPR_BASE_URL": "https://zspr.invalid"}, "api", "x")
	if code != exitAuth {
		t.Errorf("remote host: exit code = %d, want %d", code, exitAuth)
	}
	checkOutput(t, "stderr", stderr, "set ZSPR_ACCESS_TOKEN")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			t.Error("received an Authorization header")
		}
		w.Write([]byte("ok"))
	}))
	defer server.Close()
	code, stdout, _ := run(map[string]string{"ZSPR_BASE_URL": server.URL}, "api", "x")
	if code != exitOK || stdout != "ok" {
		t.Errorf("loopback: exit code = %d, stdout = %q", code, stdout)
	}
}
