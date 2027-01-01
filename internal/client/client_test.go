package client

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func send(t *testing.T, timeout time.Duration, url string) (*Response, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(timeout).Send(req)
}

func TestSendDoesNotFollowRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the redirect was followed")
	}))
	defer target.Close()
	server := httptest.NewServer(http.RedirectHandler(target.URL+"/next", http.StatusFound))
	defer server.Close()

	resp, err := send(t, DefaultTimeout, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != target.URL+"/next" {
		t.Errorf("response = %s, Location %q", resp.Status, resp.Header.Get("Location"))
	}
}

func TestSendTimeout(t *testing.T) {
	for _, stage := range []string{"headers", "body"} {
		t.Run(stage, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if stage == "body" {
					w.Write([]byte("partial"))
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			}))
			defer server.Close()

			resp, err := send(t, 100*time.Millisecond, server.URL)
			if err == nil || !strings.Contains(err.Error(), "timed out (limit 100ms)") {
				t.Errorf("Send() = %v, %v; want a timeout", resp, err)
			}
		})
	}
}

func TestSendErrorHidesURL(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()

	_, err := send(t, DefaultTimeout, server.URL+"/x?code=secret")
	if err == nil || !strings.Contains(err.Error(), "failed") || strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %v, want a failure without the query", err)
	}
}
