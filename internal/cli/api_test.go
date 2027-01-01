package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureToken = "fixture-token"

func TestAPIPreview(t *testing.T) {
	jsonFile := filepath.Join(t.TempDir(), "my payload.json")
	if err := os.WriteFile(jsonFile, []byte("{ \"name\": \"بوابة\" }"), 0o600); err != nil {
		t.Fatal(err)
	}
	const (
		base    = "https://sprintsapi.zoho.sa/"
		convert = "X-Convert-Response: true\n"
		form    = "Content-Type: application/x-www-form-urlencoded\n"
	)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"GET", []string{"zsapi/teams/"}, "GET " + base + "zsapi/teams/\n" + convert + "\nBody: none\n"},
		{"raw", []string{"x", "--raw"}, "GET " + base + "x\n\nBody: none\n"},
		{"options around fields", []string{"--raw", "x", "b=1,2", "-X", "delete", "a="}, "DELETE " + base + "x?b=1%2C2&a=\n\nBody: none\n"},
		{"existing query", []string{"x/?b=1", "a=2"}, "GET " + base + "x/?b=1&a=2\n" + convert + "\nBody: none\n"},
		{"form", []string{"x", "--form", "name=بوابة العملاء", "-X", "POST", "--form", "ids=1,2"},
			"POST " + base + "x\n" + form + convert + "\nBody: form\nname=بوابة العملاء\nids=1,2\n"},
		{"control characters", []string{"x", "-X", "DELETE", "--form", "a=1\n\x1b[2Jb=2"},
			"DELETE " + base + "x\n" + form + convert + "\nBody: form\na=\"1\\n\\x1b[2Jb=2\"\n"},
		{"JSON", []string{"x", "-X", "POST", "--json-file", jsonFile},
			"POST " + base + "x\nContent-Type: application/json\n" + convert + "\nBody: json\n{ \"name\": \"بوابة\" }\n"},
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
		{"method", []string{"x", "-X", "PUT"}, "unsupported method"},
		{"endpoint host", []string{"//example.com/x"}, "must not contain a host"},
		{"query field", []string{"x", "name"}, "key=value"},
		{"form on GET", []string{"x", "--form", "a=1"}, "cannot have a body"},
		{"multipart on DELETE", []string{"x", "-X", "DELETE", "--multipart", "a=1"}, "do not support"},
		{"two bodies", []string{"x", "-X", "POST", "--form", "a=1", "--multipart", "b=2"}, "only one"},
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
