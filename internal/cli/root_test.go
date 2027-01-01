package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestExecute(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"no arguments", []string{}, exitOK, "Usage:", ""},
		{"help", []string{"--help"}, exitOK, "Usage:", ""},
		{"version", []string{"--version"}, exitOK, "1.2.3", ""},
		{"api help", []string{"api", "--help"}, exitOK, "zspr api <endpoint>", ""},
		{"auth help", []string{"auth", "--help"}, exitOK, "zspr auth", ""},
		{"unknown command", []string{"nope"}, exitUsage, "", "unknown command"},
		{"unknown auth command", []string{"auth", "nope"}, exitUsage, "", "unknown command"},
		{"unknown option", []string{"--nope"}, exitUsage, "", "unknown flag"},
		{"missing endpoint", []string{"api"}, exitUsage, "", "requires at least 1 arg"},
		{"runtime failure", []string{"api", "zsapi/teams/"}, exitRuntime, "", "not implemented"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := run(nil, tt.args...)

			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			checkOutput(t, "stdout", stdout, tt.wantStdout)
			checkOutput(t, "stderr", stderr, tt.wantStderr)
		})
	}
}

// run executes zspr with only the given environment variables.
func run(env map[string]string, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Execute("1.2.3", args, func(name string) string { return env[name] }, &out, &errOut)
	return code, out.String(), errOut.String()
}

// checkOutput requires got to contain want, or to be empty when want is empty.
func checkOutput(t *testing.T, stream, got, want string) {
	t.Helper()
	if want == "" && got != "" {
		t.Errorf("%s = %q, want it empty", stream, got)
	}
	if !strings.Contains(got, want) {
		t.Errorf("%s = %q, want it to contain %q", stream, got, want)
	}
}
