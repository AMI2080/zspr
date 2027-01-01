package request

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFile(t *testing.T, content string) *string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "my payload.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return &path
}

// receive sends body with a query to a local server and passes the request it
// received to check.
func receive(t *testing.T, method string, body *Body, check func(*http.Request)) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if got := r.URL.RawQuery; got != "action=update" {
			t.Errorf("query = %q, want action=update", got)
		}
		check(r)
	}))
	defer server.Close()

	req, err := http.NewRequest(method, server.URL+"/x?action=update", bytes.NewReader(body.Data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", body.ContentType)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestParseMethod(t *testing.T) {
	for raw, want := range map[string]string{"get": "GET", "Post": "POST", "put": "PUT", "patch": "PATCH", "DELETE": "DELETE"} {
		if got, err := ParseMethod(raw); err != nil || got != want {
			t.Errorf("ParseMethod(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "HEAD", "OPTIONS", "GET "} {
		if _, err := ParseMethod(raw); err == nil {
			t.Errorf("ParseMethod(%q) succeeded, want an error", raw)
		}
	}
}

func TestFieldBodies(t *testing.T) {
	args := []string{"name=بوابة العملاء", "q=a+b & c=d", `ids=["2","1"]`, "k=2", "k=1", "empty=", "text=one\r\ntwo"}
	want := url.Values{
		"name": {"بوابة العملاء"}, "q": {"a+b & c=d"}, "ids": {`["2","1"]`},
		"k": {"2", "1"}, "empty": {""}, "text": {"one\r\ntwo"},
	}
	tests := []struct {
		name   string
		method string
		input  BodyInput
	}{
		{"form", http.MethodPost, BodyInput{Form: args}},
		{"form on PATCH", http.MethodPatch, BodyInput{Form: args}},
		{"form on DELETE", http.MethodDelete, BodyInput{Form: args}},
		{"multipart", http.MethodPost, BodyInput{Multipart: args}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := buildBody(tt.method, tt.input)
			if err != nil {
				t.Fatal(err)
			}
			receive(t, tt.method, body, func(r *http.Request) {
				var got url.Values
				if body.Format == MultipartBody {
					if err := r.ParseMultipartForm(1 << 20); err != nil {
						t.Error(err)
						return
					}
					got = r.MultipartForm.Value
				} else {
					// ParseForm ignores the body of a DELETE request.
					data, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					if got, err = url.ParseQuery(string(data)); err != nil {
						t.Error(err)
					}
					if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
						t.Errorf("Content-Type = %q", ct)
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("fields = %q, want %q", got, want)
				}
			})
		})
	}
}

func TestFormKeepsOrder(t *testing.T) {
	body, err := buildBody(http.MethodPost, BodyInput{Form: []string{"b=1", "a=2", "b=3"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(body.Data); got != "b=1&a=2&b=3" {
		t.Errorf("form = %q", got)
	}
}

func TestJSONBodyKeepsBytes(t *testing.T) {
	content := "{ \"name\" : \"بوابة\",\r\n  \"id\": 12345678901234567890, \"id\": 1.0 }\n"
	body, err := buildBody(http.MethodPost, BodyInput{JSONFile: writeFile(t, content)})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, http.MethodPost, body, func(r *http.Request) {
		got, err := io.ReadAll(r.Body)
		if err != nil || string(got) != content {
			t.Errorf("body = %q, %v; want %q", got, err, content)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
	})
}

func TestNoBody(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if body, err := buildBody(method, BodyInput{}); body != nil || err != nil {
			t.Errorf("buildBody(%s) = %v, %v; want no body", method, body, err)
		}
	}
}

func TestInvalidBodies(t *testing.T) {
	fields := []string{"a=1"}
	valid := writeFile(t, "{}")
	missing := filepath.Join(t.TempDir(), "missing.json")
	empty := ""
	tests := []struct {
		name   string
		method string
		input  BodyInput
		want   string
	}{
		{"form on GET", "GET", BodyInput{Form: fields}, "cannot have a body"},
		{"multipart on GET", "GET", BodyInput{Multipart: fields}, "cannot have a body"},
		{"JSON on GET", "GET", BodyInput{JSONFile: valid}, "cannot have a body"},
		{"multipart on DELETE", "DELETE", BodyInput{Multipart: fields}, "do not support"},
		{"form on PUT", "PUT", BodyInput{Form: fields}, "do not support"},
		{"multipart on PATCH", "PATCH", BodyInput{Multipart: fields}, "do not support"},
		{"JSON on DELETE", "DELETE", BodyInput{JSONFile: valid}, "do not support"},
		{"form and multipart", "POST", BodyInput{Form: fields, Multipart: fields}, "only one"},
		{"form and JSON", "POST", BodyInput{Form: fields, JSONFile: valid}, "only one"},
		{"bad form field", "POST", BodyInput{Form: []string{"a"}}, "key=value"},
		{"bad multipart field", "POST", BodyInput{Multipart: []string{"=a"}}, "key is empty"},
		{"missing file", "POST", BodyInput{JSONFile: &missing}, "read JSON file"},
		{"empty path", "POST", BodyInput{JSONFile: &empty}, "read JSON file"},
		{"empty file", "POST", BodyInput{JSONFile: writeFile(t, "")}, "invalid JSON"},
		{"broken JSON", "POST", BodyInput{JSONFile: writeFile(t, "{'a':1}")}, "invalid JSON"},
		{"two values", "POST", BodyInput{JSONFile: writeFile(t, "{} {}")}, "invalid JSON"},
		{"byte order mark", "POST", BodyInput{JSONFile: writeFile(t, "\uFEFF{}")}, "byte order mark"},
		{"UTF-16", "POST", BodyInput{JSONFile: writeFile(t, "\xff\xfe{\x00}\x00")}, "UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := buildBody(tt.method, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}
