package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/request"
)

// DefaultScopes are requested when the user does not choose scopes. Delete
// scopes are left out on purpose.
var DefaultScopes = []string{
	"ZohoSprints.teams.READ",
	"ZohoSprints.teamusers.READ",
	"ZohoSprints.projects.READ", "ZohoSprints.projects.CREATE", "ZohoSprints.projects.UPDATE",
	"ZohoSprints.sprints.READ", "ZohoSprints.sprints.CREATE", "ZohoSprints.sprints.UPDATE",
	"ZohoSprints.items.READ", "ZohoSprints.items.CREATE", "ZohoSprints.items.UPDATE",
	"ZohoSprints.release.READ", "ZohoSprints.release.CREATE", "ZohoSprints.release.UPDATE",
}

const (
	minPollInterval   = 5 * time.Second
	maxPollInterval   = time.Minute
	defaultCodeExpiry = 5 * time.Minute
)

// UsageError means that Zoho rejected something the user typed.
type UsageError struct{ message string }

func (e *UsageError) Error() string { return e.message }

// LoginOptions are the choices for one sign-in.
type LoginOptions struct {
	ClientFile      *string  // nil uses the client that findClient picks.
	BuiltInClient   bool     // Use the built-in client, even if another is stored.
	DataCenter      string   // The code of the account's data center. Empty uses the client's.
	Scopes          []string // Empty uses DefaultScopes.
	InsecureStorage bool
	Prompt          io.Writer
	OpenBrowser     func(url string) error // nil only prints the link.
	Sleep           func(context.Context, time.Duration) error
}

// Login signs the user in with Zoho's device flow.
type Login struct {
	cfg    Config
	opts   LoginOptions
	client *credstore.Client // Chosen by an option. Otherwise nil.

	// The sign-in must start in the data center of the account. Zoho documents
	// that an account can also approve a code from another one. But its website
	// sends the user to the server of the account, which rejects such a code.
	dataCenter DataCenter
	accounts   accounts
}

// NewLogin validates the options without using the credential store or the
// network. Its errors are usage or configuration errors.
func NewLogin(cfg Config, opts LoginOptions) (*Login, error) {
	l := &Login{cfg: cfg, opts: opts}
	if len(opts.Scopes) == 0 {
		l.opts.Scopes = DefaultScopes
	}
	for _, scope := range l.opts.Scopes {
		if strings.Contains(scope, ",") || request.CheckToken(scope) != nil {
			return nil, fmt.Errorf("invalid scope %q: use one scope for each --scope, without spaces or commas", scope)
		}
	}
	var err error
	if opts.ClientFile != nil {
		if l.client, err = readClientFile(cfg, *opts.ClientFile); err != nil {
			return nil, err
		}
	}
	if opts.BuiltInClient {
		if !cfg.hasBuiltInClient() {
			return nil, errors.New("this build of zspr has no built-in client: use --client-file <path>, or a release from " + latestRelease)
		}
		l.client = &cfg.BuiltInClient
	}
	return l, l.useDataCenter(opts.DataCenter)
}

// useDataCenter sends the next requests to the data center with this code.
func (l *Login) useDataCenter(code string) (err error) {
	if l.dataCenter, err = l.cfg.DataCenters.Find(code); err == nil {
		l.accounts, err = newAccounts(l.cfg, l.dataCenter)
	}
	return err
}

// readClientFile never includes the contents in an error.
func readClientFile(cfg Config, path string) (*credstore.Client, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read client file: %w", err)
	}
	var file struct {
		ID         string `json:"client_id"`
		Secret     string `json:"client_secret"`
		DataCenter string `json:"data_center"` // Optional.
	}
	// Windows editors can add a byte order mark.
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	if json.Unmarshal(data, &file) != nil {
		return nil, fmt.Errorf("invalid client file %q: it must be JSON, saved as UTF-8", path)
	}
	if request.CheckToken(file.ID) != nil || request.CheckToken(file.Secret) != nil {
		return nil, fmt.Errorf("invalid client file %q: client_id and client_secret must both be set, without spaces", path)
	}
	if _, err := cfg.DataCenters.Find(file.DataCenter); err != nil {
		return nil, fmt.Errorf("invalid client file %q: data_center: %w", path, err)
	}
	return &credstore.Client{ID: file.ID, Secret: file.Secret, DataCenter: file.DataCenter}, nil
}

// Run signs in and returns a description of where the credentials are stored.
func (l *Login) Run(ctx context.Context) (location string, err error) {
	dir, err := l.cfg.StoreDir()
	if err != nil {
		return "", err
	}
	target, other := credstore.Keyring(), credstore.File(dir)
	if l.opts.InsecureStorage {
		target, other = other, target
		l.cfg.Warn(fmt.Sprintf("the credentials will be stored without encryption in %s", target))
	} else if _, err := target.Client(); errors.Is(err, credstore.ErrUnavailable) {
		// Fail now, not after the user has approved the sign-in.
		return "", err
	}
	if names := credentialVariables(l.cfg); len(names) > 0 {
		l.cfg.Warn("zspr api will not use this sign-in while these variables are set: " + strings.Join(names, ", "))
	}

	zohoClient, err := l.findClient(dir)
	if err != nil {
		return "", err
	}
	if l.opts.DataCenter == "" {
		if err := l.useDataCenter(zohoClient.DataCenter); err != nil {
			return "", &SignInError{"this version of zspr does not know the data center of the stored client: update zspr, or " + loginWithClientFile}
		}
	}
	d, err := l.start(ctx, zohoClient)
	if err != nil {
		return "", err
	}
	l.prompt(d)
	tokens, err := l.poll(ctx, zohoClient, d)
	if err != nil {
		return "", err
	}

	// The lock is not held during the approval, which can take minutes.
	unlock, err := lockStore(ctx, dir, defaultLockTimeout)
	if err != nil {
		return "", fmt.Errorf("the sign-in was approved but not saved: %w", err)
	}
	defer unlock()
	if err := saveSignIn(target, zohoClient, tokens); err != nil {
		return "", fmt.Errorf("the sign-in was approved but not saved: %w", err)
	}
	if err := other.Clear(); err != nil {
		if !l.opts.InsecureStorage {
			// credstore.Open prefers the file while it exists.
			return "", fmt.Errorf("the sign-in was saved, but the old file is still used instead: delete %s (%w)", other, err)
		}
		if !errors.Is(err, credstore.ErrUnavailable) {
			l.cfg.Warn(fmt.Sprintf("old credentials may remain in %s: %v", other, err))
		}
	}
	return target.String(), nil
}

// findClient returns the client that an option chose. Without one, it prefers a
// client that the user imported earlier, and then the built-in one. A stored
// built-in client comes last, because it can be from an older version.
func (l *Login) findClient(dir string) (credstore.Client, error) {
	if l.client != nil {
		return *l.client, nil
	}
	store, err := credstore.Open(dir)
	if err != nil {
		return credstore.Client{}, err
	}
	zohoClient, err := store.Client()
	if l.cfg.hasBuiltInClient() {
		if err != nil || zohoClient.BuiltIn {
			return l.cfg.BuiltInClient, nil
		}
	}
	switch {
	case err == nil:
		return zohoClient, nil
	// With --insecure-storage, an unavailable system store only means that
	// there is no client to reuse.
	case errors.Is(err, credstore.ErrNotFound), errors.Is(err, credstore.ErrUnavailable):
		return zohoClient, &SignInError{"this build of zspr has no Zoho client: " + loginWithClientFile + ", or use a release from " + latestRelease}
	default:
		return zohoClient, fmt.Errorf("%w (or pass --client-file <path>)", err)
	}
}

// device is a validated reply to the sign-in request.
type device struct {
	code         string // Secret, unlike userCode.
	userCode     string
	link         string
	completeLink string // Contains userCode. Empty if it cannot be trusted.
	interval     time.Duration
	expiry       time.Time
}

var userCodePattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,32}$`)

func (l *Login) start(ctx context.Context, zc credstore.Client) (device, error) {
	now := l.cfg.Now()
	r, err := l.accounts.post(ctx, "/oauth/v3/device/code", url.Values{
		"grant_type":  {"device_request"},
		"client_id":   {zc.ID},
		"scope":       {strings.Join(l.opts.Scopes, ",")},
		"access_type": {"offline"},
		"prompt":      {"consent"}, // Without it, Zoho may omit the refresh token on a repeat sign-in.
	})
	if err != nil {
		return device{}, fmt.Errorf("start the sign-in: %w", err)
	}
	if !r.throttled() {
		if err := l.clientError(r, zc); err != nil {
			return device{}, err
		}
		// Zoho documents general_error as the result of a scope that does not exist.
		if r.errorName == "invalid_scope" || r.errorName == "general_error" {
			return device{}, &UsageError{fmt.Sprintf("Zoho rejected the request (%s): check the --scope values", r.errorName)}
		}
	}

	var body struct {
		DeviceCode   string      `json:"device_code"`
		UserCode     string      `json:"user_code"`
		Link         string      `json:"verification_url"`
		CompleteLink string      `json:"verification_uri_complete"`
		Interval     json.Number `json:"interval"`   // In milliseconds.
		ExpiresIn    json.Number `json:"expires_in"` // In milliseconds.
	}
	if err := r.decode(&body); err != nil {
		return device{}, fmt.Errorf("start the sign-in: %w", err)
	}
	if request.CheckToken(body.DeviceCode) != nil || !userCodePattern.MatchString(body.UserCode) {
		return device{}, fmt.Errorf("start the sign-in: %w", errUnexpectedReply)
	}
	if !l.accounts.trusts(body.Link) {
		return device{}, errors.New("start the sign-in: the accounts server sent a link that does not lead to a Zoho sign-in server")
	}
	if !l.accounts.trusts(body.CompleteLink) {
		body.CompleteLink = ""
	}
	return device{
		code:         body.DeviceCode,
		userCode:     body.UserCode,
		link:         body.Link,
		completeLink: body.CompleteLink,
		interval:     milliseconds(body.Interval, minPollInterval, maxPollInterval, minPollInterval),
		expiry:       now.Add(milliseconds(body.ExpiresIn, 30*time.Second, time.Hour, defaultCodeExpiry)),
	}, nil
}

// milliseconds returns fallback for a value that is missing or out of range.
func milliseconds(n json.Number, low, high, fallback time.Duration) time.Duration {
	ms, err := n.Int64()
	if err != nil || ms < low.Milliseconds() || ms > high.Milliseconds() {
		return fallback
	}
	return time.Duration(ms) * time.Millisecond
}

// zohoAccountsHosts are Zoho's sign-in servers in every data center, from
// https://accounts.zoho.com/oauth/serverinfo. Zoho's documentation shows one
// data center returning a link to another.
var zohoAccountsHosts = []string{
	"accounts.zoho.ae", "accounts.zoho.com", "accounts.zoho.com.au", "accounts.zoho.eu",
	"accounts.zoho.in", "accounts.zoho.jp", "accounts.zoho.sa", "accounts.zoho.sg",
	"accounts.zoho.uk", "accounts.zohocloud.ca", "accounts.zohohq.in",
}

// trusts reports whether link leads to this server or another Zoho sign-in
// server, and is safe to print and to pass to another program. Only a loopback
// override can use plain HTTP.
func (a accounts) trusts(link string) bool {
	if request.CheckToken(link) != nil || strings.ContainsAny(link, "\"'<>\\^`{|}") {
		return false
	}
	u, err := url.Parse(link)
	if err != nil || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Host)
	if u.Scheme == "https" && slices.Contains(zohoAccountsHosts, host) {
		return true
	}
	return host == strings.ToLower(a.base.Host) && (u.Scheme == "https" || u.Scheme == a.base.Scheme)
}

func (l *Login) prompt(d device) {
	fmt.Fprintf(l.opts.Prompt, "To sign in, open this link and enter the code:\n\n  Link: %s\n  Code: %s\n\n", d.link, d.userCode)
	if l.opts.OpenBrowser != nil && d.completeLink != "" {
		if l.opts.OpenBrowser(d.completeLink) != nil {
			fmt.Fprintln(l.opts.Prompt, "The browser could not be opened. Use the link above.")
		}
	}
	fmt.Fprintln(l.opts.Prompt, "Waiting for approval. Press Ctrl+C to cancel.")
}

// poll waits until the user approves or refuses, or the code expires.
func (l *Login) poll(ctx context.Context, zc credstore.Client, d device) (credstore.Tokens, error) {
	form := url.Values{
		"grant_type":    {"device_token"},
		"client_id":     {zc.ID},
		"client_secret": {zc.Secret},
		"code":          {d.code},
	}
	interval := d.interval
	var temporary error // The last poll's failure, if it was temporary.
	moved := false      // Whether Zoho named another data center for the account.
	for {
		if err := l.opts.Sleep(ctx, min(interval, d.expiry.Sub(l.cfg.Now()))); err != nil {
			return credstore.Tokens{}, err
		}
		if !l.cfg.Now().Before(d.expiry) {
			if temporary != nil {
				return credstore.Tokens{}, &SignInError{fmt.Sprintf("the code expired: run zspr auth login again (last problem: %v)", temporary)}
			}
			return credstore.Tokens{}, errCodeExpired
		}

		r, err := l.accounts.post(ctx, "/oauth/v3/device/token", form)
		if ctx.Err() != nil {
			return credstore.Tokens{}, ctx.Err()
		}
		temporary = err
		if err != nil {
			continue
		}
		if r.throttled() {
			// Stopping would waste an approval that the user may already have given.
			interval += 5 * time.Second
			temporary = r.decode(nil)
			continue
		}
		if err := l.clientError(r, zc); err != nil {
			return credstore.Tokens{}, err
		}
		switch r.errorName {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5 * time.Second
			continue
		case "access_denied":
			return credstore.Tokens{}, &SignInError{"the sign-in was refused: run zspr auth login to try again"}
		case "expired":
			return credstore.Tokens{}, errCodeExpired
		case "other_dc":
			// The user has approved, and the same code now works only there.
			if moved || r.location == "" {
				return credstore.Tokens{}, &SignInError{"the sign-in failed: Zoho did not say which data center this account belongs to"}
			}
			if l.useDataCenter(r.location) != nil {
				return credstore.Tokens{}, &SignInError{fmt.Sprintf("zspr does not support the Zoho data center of this account (%s)", printableName(r.location))}
			}
			moved = true
			continue
		}
		if r.status >= 500 {
			temporary = r.decode(nil)
			continue
		}
		if r.errorName != "" {
			return credstore.Tokens{}, &SignInError{fmt.Sprintf("the sign-in failed: the accounts server reported %s", printableName(r.errorName))}
		}
		return l.tokens(r)
	}
}

// clientError is reply.clientError, except in another data center than the one
// of the client. There, the client is probably only not enabled.
func (l *Login) clientError(r reply, zc credstore.Client) error {
	err := r.clientError(l.cfg, zc, StoredSignIn)
	home, homeErr := l.cfg.DataCenters.Find(zc.DataCenter)
	if err == nil || homeErr != nil || home == l.dataCenter {
		return err
	}
	fix := "enable it there in the Zoho API console, with the same credentials for all data centers"
	if zc.BuiltIn {
		fix = "report this at https://github.com/AMI2080/zspr/issues, or sign in with your own Zoho client: zspr auth login --client-file <path>"
	}
	return &SignInError{fmt.Sprintf("this Zoho client does not work for accounts in the %s data center (%s): %s", l.dataCenter.Name, r.errorName, fix)}
}

var errCodeExpired = &SignInError{"the code expired before the sign-in was approved: run zspr auth login again. " +
	"If the browser showed an error, check that you chose the data center of your account"}

func (l *Login) tokens(r reply) (credstore.Tokens, error) {
	g, err := r.grant()
	if err != nil {
		return credstore.Tokens{}, fmt.Errorf("finish the sign-in: %w", err)
	}
	if request.CheckToken(g.RefreshToken) != nil {
		return credstore.Tokens{}, &SignInError{"Zoho did not return a refresh token, so nothing was stored: " +
			"remove this app from the connected apps in your Zoho account, then run zspr auth login again"}
	}
	scopes := strings.FieldsFunc(g.Scope, func(c rune) bool { return c == ' ' || c == ',' })
	if len(scopes) == 0 {
		scopes = l.opts.Scopes
	}
	return credstore.Tokens{
		RefreshToken: g.RefreshToken,
		AccessToken:  g.AccessToken,
		Expiry:       l.cfg.Now().Add(time.Duration(g.ExpiresIn) * time.Second),
		Scopes:       scopes,
		DataCenter:   l.dataCenter.Code,
	}, nil
}

// saveSignIn replaces the sign-in in store. If it fails, it puts the previous
// client back, because the previous tokens work only with that client.
func saveSignIn(store *credstore.Store, zc credstore.Client, tokens credstore.Tokens) error {
	previous, previousErr := store.Client()
	err := store.SaveClient(zc)
	if err == nil {
		err = store.SaveTokens(tokens)
	}
	if err == nil {
		return nil
	}

	var undo error
	if previousErr == nil {
		undo = store.SaveClient(previous)
	} else {
		// There was no usable sign-in here. Leaving a new file behind would
		// also hide the one in the system credential store.
		undo = store.Clear()
	}
	if undo != nil {
		return fmt.Errorf("%w (the previous sign-in could not be restored: %w)", err, undo)
	}
	return err
}
