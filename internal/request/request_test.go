package request

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPRequestMatchesPreview(t *testing.T) {
	var got *http.Request
	var gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		got, gotBody = r, string(data)
	}))
	defer server.Close()

	req, err := Build(Spec{
		BaseURL:   server.URL,
		Method:    "post",
		Endpoint:  "zsapi/a%2Fb/?z=1",
		Query:     []string{"name=بوابة", "a=1,2"},
		Body:      BodyInput{Form: []string{"b=x y", "a=1"}},
		UserAgent: "zspr/test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := req.SetToken("fixture-token"); err != nil {
		t.Fatal(err)
	}

	httpReq, err := req.HTTPRequest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if gotBody != "b=x%20y&a=1" {
		t.Errorf("body = %q", gotBody)
	}
	if auth := got.Header.Get("Authorization"); auth != "Zoho-oauthtoken fixture-token" {
		t.Errorf("Authorization = %q", auth)
	}

	var preview strings.Builder
	if err := req.Preview(&preview, false); err != nil {
		t.Fatal(err)
	}
	want := got.Method + " " + server.URL + got.RequestURI + "\n" +
		"Authorization: <redacted>\n" +
		"Content-Type: " + got.Header.Get("Content-Type") + "\n" +
		"User-Agent: " + got.Header.Get("User-Agent") + "\n" +
		"X-Convert-Response: " + got.Header.Get("X-Convert-Response") + "\n" +
		"\nBody: form\nb=x y\na=1\n"
	if preview.String() != want {
		t.Errorf("preview = %q\nwant      %q", preview.String(), want)
	}
}

func TestSetToken(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		token   string
		wantErr string
	}{
		{"https", "https://example.com", "abc.123", ""},
		{"localhost", "http://LOCALHOST:8080", "abc", ""},
		{"IPv4 loopback", "http://127.1.2.3:8080", "abc", ""},
		{"IPv6 loopback", "http://[::1]:8080", "abc", ""},
		{"plain HTTP", "http://example.com", "secret", "plain HTTP"},
		{"HTTP on a local network", "http://192.168.1.2", "secret", "plain HTTP"},
		{"misleading host", "http://localhost.example.com", "secret", "plain HTTP"},
		{"misleading address", "http://127.0.0.1.example.com", "secret", "plain HTTP"},
		{"empty", "https://example.com", "", "empty"},
		{"inner space", "https://example.com", "secret x", "invalid characters"},
		{"line break", "https://example.com", "secret\r\nX-Evil: 1", "invalid characters"},
		{"non-ASCII", "https://example.com", "secret\u00a0", "invalid characters"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := Build(Spec{BaseURL: tt.baseURL, Method: "GET", Endpoint: "x"})
			if err != nil {
				t.Fatal(err)
			}
			err = req.SetToken(tt.token)
			if tt.wantErr == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error %q contains the token", err)
			}
			if req.header.Get("Authorization") != "" {
				t.Error("a rejected token was attached")
			}
		})
	}
}
