package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/AMI2080/zspr/internal/auth"
	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/request"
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
	if os.Getenv(helperEnv) != "" {
		os.Exit(runHelper())
	}
	os.Exit(m.Run())
}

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
	return runWith(context.Background(), testSettings(env), args...)
}

func testSettings(env map[string]string) settings {
	return settings{
		build:       Build{Version: "1.2.3"},
		getenv:      func(name string) string { return env[name] },
		http:        client.New(client.DefaultTimeout),
		dataCenters: auth.ZohoDataCenters,
		storeDir:    func() (string, error) { return "", errors.New("the test did not set a store directory") },
		now:         time.Now,
		openBrowser: func(string) error { return errors.New("the test did not expect a browser") },
		sleep:       sleep,
	}
}

// onlyAPI makes url the API of the default data center, and the only one.
func onlyAPI(url string) auth.DataCenters {
	return auth.DataCenters{{Code: "sa", Name: "Test", Accounts: "https://accounts.invalid", API: url}}
}

func runWith(ctx context.Context, s settings, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = execute(ctx, s, args, &out, &errOut)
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
