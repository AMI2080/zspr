package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/request"
)

// accounts is the sign-in server of one data center. Errors never contain a response body,
// which could repeat secrets.
type accounts struct {
	base      *url.URL
	http      *client.Client
	userAgent string
}

// newAccounts returns the sign-in server of dc. An override from the environment
// replaces the server of every data center. It can only be a loopback address,
// because the server receives the client secret and refresh token.
func newAccounts(cfg Config, dc DataCenter) (accounts, error) {
	a := accounts{http: cfg.HTTP, userAgent: cfg.UserAgent}
	override := strings.TrimSpace(cfg.Getenv("ZSPR_ACCOUNTS_URL"))
	var err error
	if override == "" {
		a.base, err = request.ParseBaseURL(dc.Accounts)
		return a, err
	}
	if a.base, err = request.ParseBaseURL(override); err != nil {
		return a, fmt.Errorf("ZSPR_ACCOUNTS_URL: %w", err)
	}
	if !request.IsLoopbackHost(a.base.Hostname()) {
		return a, errors.New("ZSPR_ACCOUNTS_URL must be a loopback address, such as http://127.0.0.1:8080")
	}
	return a, nil
}

// reply is a response from the accounts server. Zoho can name an error with any
// HTTP status, including 200.
type reply struct {
	status      int
	body        []byte
	errorName   string
	description string
	location    string // The user's data center, with the error other_dc.
}

// post sends form in the request body. Zoho documents these values as query
// parameters. A body keeps them out of URLs; the live verification must still
// confirm that Zoho accepts it.
func (a accounts) post(ctx context.Context, path string, form url.Values) (reply, error) {
	return a.postAs(ctx, nil, path, form)
}

// postAs is post with the client in the Authorization header, unless it is nil.
func (a accounts) postAs(ctx context.Context, zc *credstore.Client, path string, form url.Values) (reply, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base.JoinPath(path).String(), strings.NewReader(form.Encode()))
	if err != nil {
		return reply{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", a.userAgent)
	if zc != nil {
		req.SetBasicAuth(zc.ID, zc.Secret)
	}
	resp, err := a.http.Send(req)
	if err != nil {
		return reply{}, err
	}

	r := reply{status: resp.StatusCode, body: resp.Body}
	var named struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
		Location    string `json:"user_location"`
	}
	if json.Unmarshal(resp.Body, &named) == nil {
		r.errorName, r.description, r.location = named.Error, named.Description, named.Location
	}
	return r, nil
}

func (r reply) throttled() bool {
	return r.status == http.StatusTooManyRequests ||
		r.errorName == "Access Denied" && strings.Contains(strings.ToLower(r.description), "too many requests")
}

// decode reads a successful reply into out, or explains the failure.
func (r reply) decode(out any) error {
	switch {
	case r.throttled():
		return errors.New("Zoho is limiting token requests: wait a few minutes, then try again")
	case r.errorName != "":
		return fmt.Errorf("the accounts server reported %s", printableName(r.errorName))
	case r.status < 200 || r.status > 299:
		return fmt.Errorf("the accounts server returned HTTP %d", r.status)
	case json.Unmarshal(r.body, out) != nil:
		return errUnexpectedReply
	}
	return nil
}

var errUnexpectedReply = errors.New("the accounts server sent an unexpected response")

// grant is a successful token response.
type grant struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"` // Not expected after a refresh.
	ExpiresIn    int64  `json:"expires_in"`    // In seconds.
	Scope        string `json:"scope"`
}

func (r reply) grant() (grant, error) {
	var g grant
	if err := r.decode(&g); err != nil {
		return grant{}, err
	}
	if g.ExpiresIn <= 0 || request.CheckToken(g.AccessToken) != nil {
		return grant{}, errUnexpectedReply
	}
	return g, nil
}

// clientError returns an error if Zoho rejected the ID or secret of zc. It names
// only the fixes that work for the origin of zc.
func (r reply) clientError(cfg Config, zc credstore.Client, source Source) error {
	if r.errorName != "invalid_client" && r.errorName != "invalid_client_secret" {
		return nil
	}
	const newFile = "Zoho rejected the client (%s): get a current client file from your administrator, then "
	format := newFile + loginWithClientFile
	switch {
	case source == RefreshTokenEnv:
		format = newFile + "replace ZSPR_CLIENT_ID and ZSPR_CLIENT_SECRET"
	case zc.BuiltIn && cfg.hasBuiltInClient() && zc != cfg.BuiltInClient:
		// The user has already changed versions, so only the sign-in is old.
		format = "the stored sign-in belongs to another version of zspr, and Zoho no longer accepts it (%s): run zspr auth login"
	case zc.BuiltIn:
		format = "this version of zspr can no longer sign in to Zoho (%s).\n\n" +
			"To fix this, download the latest version, then run zspr auth login:\n" +
			"  " + latestRelease + "\n\n" +
			"Or sign in with your own Zoho client:\n" +
			"  zspr auth login --client-file <path>\n\n" +
			"For scripts, see the environment variables in: zspr api --help"
	case cfg.hasBuiltInClient():
		format += ", or run zspr auth login --built-in-client"
	}
	return &SignInError{fmt.Sprintf(format, r.errorName)}
}

const (
	loginWithClientFile = "run zspr auth login --client-file <path>"
	latestRelease       = "https://github.com/AMI2080/zspr/releases/latest"
)

// errorName has no digits or punctuation, so it cannot match a Zoho token or
// client secret that a server repeats.
var errorName = regexp.MustCompile(`^[A-Za-z_ ]{1,40}$`)

func printableName(name string) string {
	if errorName.MatchString(name) {
		return fmt.Sprintf("%q", name)
	}
	return "an unknown error"
}
