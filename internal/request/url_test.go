package request

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestParseFields(t *testing.T) {
	got, err := ParseFields([]string{"b=2", "a=x=y", "b=", "ids=1,2"})
	want := []Field{{"b", "2"}, {"a", "x=y"}, {"b", ""}, {"ids", "1,2"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseFields() = %v, %v; want %v", got, err, want)
	}
	for _, arg := range []string{"", "name", "=value"} {
		if _, err := ParseFields([]string{arg}); err == nil {
			t.Errorf("ParseFields(%q) succeeded, want an error", arg)
		}
	}
}

func TestParseBaseURL(t *testing.T) {
	for _, raw := range []string{"https://example.com", "http://127.0.0.1:8080/", "http://[::1]:80"} {
		if _, err := ParseBaseURL(raw); err != nil {
			t.Errorf("ParseBaseURL(%q): %v", raw, err)
		}
	}
	for _, raw := range []string{
		"", "example.com", "ftp://example.com", "https://", "https://:8080", "https://u:p@example.com",
		"https://example.com/api", "https://example.com?", "https://example.com?a=1", "https://example.com#x",
	} {
		if _, err := ParseBaseURL(raw); err == nil {
			t.Errorf("ParseBaseURL(%q) succeeded, want an error", raw)
		}
	}
}

func TestParseBaseURLHidesValue(t *testing.T) {
	for _, raw := range []string{
		"https://user:secret@example.com", "https://user:secret", "https://user:secret@exa mple.com",
		"https://user:%secret@example.com", "user:secret@example.com", "https:user:secret@example.com",
		"https:///user:secret@example.com", "https://example.com/secret", "https://example.com?secret",
	} {
		if _, err := ParseBaseURL(raw); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("ParseBaseURL(%q) error = %v, want one without the value", raw, err)
		}
	}
}

func TestBuildURL(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		query    []Field
		want     string
	}{
		{"plain", "zsapi/teams/", nil, "/zsapi/teams/"},
		{"leading slash", "/zsapi/teams", nil, "/zsapi/teams"},
		{"ordered and repeated", "x", []Field{{"b", "1"}, {"a", ""}, {"b", "2"}}, "/x?b=1&a=&b=2"},
		{"appended", "x/?z=1&a=2", []Field{{"b", "3"}}, "/x/?z=1&a=2&b=3"},
		{"trailing separator", "x?a=1&", []Field{{"b", "2"}}, "/x?a=1&b=2"},
		{"empty query", "x?", nil, "/x"},
		{"existing escapes", "a%2Fb?t=%5B2%5d", nil, "/a%2Fb?t=%5B2%5d"},
		{"unescaped input", "a b?n=مرحبا x", nil, "/a%20b?n=%D9%85%D8%B1%D8%AD%D8%A8%D8%A7%20x"},
		{"special values", "x", []Field{{"q", "a+b&c=d,e%2F ع"}}, "/x?q=a%2Bb%26c%3Dd%2Ce%252F%20%D8%B9"},
	}
	base := &url.URL{Scheme: "https", Host: "example.com"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := buildURL(base, tt.endpoint, tt.query)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := u.String(), "https://example.com"+tt.want; got != want {
				t.Errorf("buildURL() = %s, want %s", got, want)
			}
		})
	}

	for _, endpoint := range []string{
		"", "//evil.example/x", "https://evil.example/x", "C:/Program Files/Git/zsapi/teams/",
		"x#y", "x%", "x%zz", "x?a=%2", "x\ny",
	} {
		if u, err := buildURL(base, endpoint, nil); err == nil {
			t.Errorf("buildURL(%q) = %s, want an error", endpoint, u)
		}
	}
}

func TestQueryDecodesToOriginalValues(t *testing.T) {
	fields := []Field{{"name", "بوابة العملاء"}, {"q", `a+b & c=d, "e" 100%`}, {"empty", ""}}
	u, err := buildURL(&url.URL{Scheme: "https", Host: "example.com"}, "x", fields)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fields {
		if got := u.Query()[f.Key]; !reflect.DeepEqual(got, []string{f.Value}) {
			t.Errorf("%s = %q, want %q", f.Key, got, f.Value)
		}
	}
}
