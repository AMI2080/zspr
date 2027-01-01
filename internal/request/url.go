package request

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const (
	unreserved = "-._~"
	pathChars  = unreserved + "!$&'()*+,;=:@/"
	queryChars = pathChars + "?"
)

var schemePrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// ParseBaseURL accepts a scheme, host, and optional port. Its errors leave out
// the value, because a malformed one can hold credentials in any part. For
// example, url.Parse reports "https://user:password" as an invalid port.
func ParseBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid base URL: check its host and port")
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, errors.New("invalid base URL: it must start with http:// or https://")
	case u.Hostname() == "":
		return nil, errors.New("invalid base URL: the host is missing")
	case u.User != nil:
		return nil, errors.New("invalid base URL: it must not contain a username or password")
	case u.Path != "" && u.Path != "/", strings.ContainsAny(raw, "?#"):
		return nil, errors.New("invalid base URL: use only the scheme, host, and port")
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

// buildURL joins the endpoint to base and appends query to any query already
// in the endpoint. Existing percent-encoding is preserved.
func buildURL(base *url.URL, endpoint string, query []Field) (*url.URL, error) {
	if err := checkEndpoint(endpoint); err != nil {
		return nil, err
	}

	path, rawQuery, _ := strings.Cut(endpoint, "?")
	path, err := encodeRemaining("/"+strings.TrimPrefix(path, "/"), pathChars)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint path: %w", err)
	}
	rawQuery, err = encodeRemaining(rawQuery, queryChars)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint query: %w", err)
	}
	if len(query) > 0 {
		if rawQuery != "" && !strings.HasSuffix(rawQuery, "&") {
			rawQuery += "&"
		}
		rawQuery += encodeFields(query)
	}

	decodedPath, err := url.PathUnescape(path)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint path: %w", err)
	}
	return &url.URL{
		Scheme:   base.Scheme,
		Host:     base.Host,
		Path:     decodedPath,
		RawPath:  path,
		RawQuery: rawQuery,
	}, nil
}

func checkEndpoint(endpoint string) error {
	switch {
	case endpoint == "":
		return errors.New("the endpoint is empty")
	case strings.HasPrefix(endpoint, "//"):
		return fmt.Errorf("invalid endpoint %q: it must not contain a host", endpoint)
	case schemePrefix.MatchString(endpoint):
		return fmt.Errorf("invalid endpoint %q: use only the path, such as zsapi/teams/. "+
			"Git Bash can rewrite a leading slash as a file path, so leave it out", endpoint)
	case strings.Contains(endpoint, "#"):
		return fmt.Errorf("invalid endpoint %q: write # as %%23", endpoint)
	case strings.ContainsFunc(endpoint, unicode.IsControl):
		return fmt.Errorf("invalid endpoint %q: it contains control characters", endpoint)
	}
	return nil
}

// encodeRemaining percent-encodes bytes that are not letters, digits, or in
// allowed. It keeps valid %XX sequences and rejects malformed ones.
func encodeRemaining(s, allowed string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '%':
			if i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
				return "", errors.New("% must be followed by two hexadecimal digits; write a literal % as %25")
			}
			b.WriteString(s[i : i+3])
			i += 2
		case isAlphanumeric(c), strings.IndexByte(allowed, c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String(), nil
}

func isAlphanumeric(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
