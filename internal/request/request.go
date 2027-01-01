package request

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// Spec is the command-line input for one API request.
type Spec struct {
	BaseURL   string
	Method    string
	Endpoint  string
	Query     []string // key=value arguments.
	Body      BodyInput
	Raw       bool    // Keep Zoho's native response format.
	IfMatch   *string // The If-Match header; nil when the option was not given.
	UserAgent string
}

// Request is a validated API request. Preview and HTTPRequest both read it, so
// a preview shows what would be sent.
type Request struct {
	method string
	url    *url.URL
	header http.Header
	body   *Body // nil when there is no body.
}

// Build validates spec and returns the request it describes.
func Build(spec Spec) (*Request, error) {
	base, err := ParseBaseURL(spec.BaseURL)
	if err != nil {
		return nil, err
	}
	method, err := ParseMethod(spec.Method)
	if err != nil {
		return nil, err
	}
	query, err := ParseFields(spec.Query)
	if err != nil {
		return nil, err
	}
	u, err := buildURL(base, spec.Endpoint, query)
	if err != nil {
		return nil, err
	}
	body, err := buildBody(method, spec.Body)
	if err != nil {
		return nil, err
	}

	header := http.Header{}
	header.Set("User-Agent", spec.UserAgent)
	if !spec.Raw {
		header.Set("x-convert-response", "true")
	}
	if body != nil {
		header.Set("Content-Type", body.ContentType)
	}
	if spec.IfMatch != nil {
		if !isVisibleASCII(*spec.IfMatch) {
			return nil, errors.New("the --if-match value is empty or contains spaces or other invalid characters")
		}
		header.Set("If-Match", *spec.IfMatch)
	}
	return &Request{method: method, url: u, header: header, body: body}, nil
}

// SetToken attaches an access token. It refuses to expose the token over plain
// HTTP, except to this machine. Errors never contain the token.
func (r *Request) SetToken(token string) error {
	if err := CheckToken(token); err != nil {
		return err
	}
	if r.url.Scheme != "https" && !r.IsLoopback() {
		return fmt.Errorf("refusing to send an access token to %s over plain HTTP: use https://", r.url.Host)
	}
	r.header.Set("Authorization", "Zoho-oauthtoken "+token)
	return nil
}

// CheckToken rejects a token that cannot be sent in a header. Anything outside
// visible ASCII is a copying mistake or a damaged response.
func CheckToken(token string) error {
	if !isVisibleASCII(token) {
		return errors.New("the access token is empty or contains spaces or other invalid characters")
	}
	return nil
}

// isVisibleASCII reports whether s is not empty and has only visible ASCII.
func isVisibleASCII(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(c rune) bool { return c <= ' ' || c > '~' })
}

// Origin returns the scheme and host that the request goes to.
func (r *Request) Origin() string { return r.url.Scheme + "://" + r.url.Host }

// SetOrigin sends the request to the server at base instead. The path and query
// stay the same, so base must be an address without a path.
func (r *Request) SetOrigin(base string) error {
	u, err := ParseBaseURL(base)
	if err != nil {
		return err
	}
	r.url.Scheme, r.url.Host = u.Scheme, u.Host
	return nil
}

// IsLoopback reports whether the request goes to this machine.
func (r *Request) IsLoopback() bool { return IsLoopbackHost(r.url.Hostname()) }

// IsLoopbackHost reports whether host, without a port, names this machine.
func IsLoopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

// HTTPRequest returns the request in the form that net/http sends.
func (r *Request) HTTPRequest(ctx context.Context) (*http.Request, error) {
	var body io.Reader
	if r.body != nil {
		body = bytes.NewReader(r.body.Data)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header = r.header.Clone()
	return req, nil
}

// Preview writes a readable form of the request with the token redacted.
// needsToken shows the Authorization header even if SetToken was not called,
// because getting the real token can need the credential store or the network.
func (r *Request) Preview(w io.Writer, needsToken bool) error {
	header := r.header.Clone()
	if needsToken {
		header.Set("Authorization", "")
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s\n", r.method, r.url)
	for _, name := range slices.Sorted(maps.Keys(header)) {
		value := header.Get(name)
		if name == "Authorization" {
			value = "<redacted>"
		}
		fmt.Fprintf(&b, "%s: %s\n", name, value)
	}
	b.WriteByte('\n')
	r.body.preview(&b)

	_, err := w.Write(b.Bytes())
	return err
}

func (body *Body) preview(b *bytes.Buffer) {
	if body == nil {
		b.WriteString("Body: none\n")
		return
	}
	fmt.Fprintf(b, "Body: %s\n", body.Format)
	if body.Format == JSONBody {
		b.Write(body.Data)
		if !bytes.HasSuffix(body.Data, []byte("\n")) {
			b.WriteByte('\n')
		}
		return
	}
	for _, f := range body.Fields {
		fmt.Fprintf(b, "%s=%s\n", printable(f.Key), printable(f.Value))
	}
}

// printable quotes s only if it contains control characters, which could break
// the one-field-per-line layout or change the terminal.
func printable(s string) string {
	if strings.ContainsFunc(s, unicode.IsControl) {
		return fmt.Sprintf("%q", s)
	}
	return s
}
