// Package auth chooses the credentials for an API request and keeps the access
// token fresh.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/request"
)

const (
	// A stored access token this close to its expiry is not reused.
	expiryMargin = 5 * time.Minute

	// The lock is normally held for one refresh, which client.DefaultTimeout limits.
	defaultLockTimeout = 45 * time.Second
)

// Source says where the access token comes from.
type Source int

const (
	NoSource        Source = iota // No token can be used.
	AccessTokenEnv                // ZSPR_ACCESS_TOKEN.
	RefreshTokenEnv               // ZSPR_REFRESH_TOKEN and the client variables.
	StoredSignIn                  // The credential store.
)

// SignInError means that only new credentials can fix the problem. It never
// contains secrets.
type SignInError struct{ message string }

func (e *SignInError) Error() string { return e.message }

// Config holds what this package needs from outside.
type Config struct {
	Getenv      func(string) string
	HTTP        *client.Client
	UserAgent   string
	DataCenters DataCenters
	StoreDir    func() (string, error) // Called only when the store is needed.
	Now         func() time.Time
	Warn        func(message string)

	// BuiltInClient is the client that came with this build. It is empty in
	// builds from source. Anyone can extract it, so it is not a secret.
	BuiltInClient credstore.Client
}

func (cfg Config) hasBuiltInClient() bool { return cfg.BuiltInClient != credstore.Client{} }

// Credentials provides the access token from one source.
type Credentials struct {
	Source Source

	cfg          Config
	dataCenter   DataCenter // For the two sources from the environment.
	lockTimeout  time.Duration
	accessToken  string           // For AccessTokenEnv.
	client       credstore.Client // For RefreshTokenEnv, as is refreshToken.
	refreshToken string
}

// Choose picks the source by priority, without reading the credential store or
// using the network. Its errors are configuration errors.
//
// trustedAPI says whether the request goes to an API in cfg.DataCenters. Other hosts only
// get a token that the user set explicitly.
func Choose(cfg Config, trustedAPI bool) (*Credentials, error) {
	getenv := func(name string) string { return strings.TrimSpace(cfg.Getenv(name)) }
	c := &Credentials{cfg: cfg, lockTimeout: defaultLockTimeout}
	var err error
	if c.dataCenter, err = cfg.DataCenters.Find(getenv("ZSPR_DATA_CENTER")); err != nil {
		return nil, fmt.Errorf("ZSPR_DATA_CENTER: %w", err)
	}

	if c.accessToken = getenv("ZSPR_ACCESS_TOKEN"); c.accessToken != "" {
		if err := request.CheckToken(c.accessToken); err != nil {
			return nil, fmt.Errorf("ZSPR_ACCESS_TOKEN: %w", err)
		}
		c.Source = AccessTokenEnv
		return c, nil
	}
	if !trustedAPI {
		return c, nil
	}

	if _, err := newAccounts(cfg, c.dataCenter); err != nil {
		return nil, err
	}

	var missing []string
	read := func(name string) string {
		value := getenv(name)
		if value == "" {
			missing = append(missing, name)
		}
		return value
	}
	c.client = credstore.Client{ID: read("ZSPR_CLIENT_ID"), Secret: read("ZSPR_CLIENT_SECRET")}
	c.refreshToken = read("ZSPR_REFRESH_TOKEN")
	switch len(missing) {
	case 0:
		c.Source = RefreshTokenEnv
	case 3:
		c.Source = StoredSignIn
	default:
		return nil, fmt.Errorf("ZSPR_CLIENT_ID, ZSPR_CLIENT_SECRET, and ZSPR_REFRESH_TOKEN are needed together: set %s",
			strings.Join(missing, " and "))
	}
	return c, nil
}

// DataCenter returns the one that the credentials belong to. Only for the stored
// sign-in, it reads the credential store.
func (c *Credentials) DataCenter() (DataCenter, error) {
	if c.Source != StoredSignIn {
		return c.dataCenter, nil
	}
	status, err := c.StoredStatus()
	return status.DataCenter, err
}

// credentialVariables lists the variables that are set and that Choose would use
// before the stored sign-in.
func credentialVariables(cfg Config) []string {
	var set []string
	for _, name := range []string{"ZSPR_ACCESS_TOKEN", "ZSPR_CLIENT_ID", "ZSPR_CLIENT_SECRET", "ZSPR_REFRESH_TOKEN"} {
		if strings.TrimSpace(cfg.Getenv(name)) != "" {
			set = append(set, name)
		}
	}
	return set
}

// Token returns an access token, refreshing it if needed.
func (c *Credentials) Token(ctx context.Context) (string, error) {
	switch c.Source {
	case AccessTokenEnv:
		return c.accessToken, nil
	case RefreshTokenEnv:
		g, err := c.refresh(ctx, c.dataCenter, c.client, c.refreshToken)
		return g.AccessToken, err
	case StoredSignIn:
		return c.storedToken(ctx)
	default:
		return "", errors.New("no access token")
	}
}

func (c *Credentials) storedToken(ctx context.Context) (string, error) {
	dir, err := c.cfg.StoreDir()
	if err != nil {
		return "", err
	}
	_, tokens, err := openTokens(dir)
	if err != nil {
		return "", signInIfMissing(err)
	}
	if _, err := c.cfg.storedDataCenter(tokens.DataCenter); err != nil {
		return "", err
	}
	if c.fresh(tokens) {
		return tokens.AccessToken, nil
	}

	unlock, err := lockStore(ctx, dir, c.lockTimeout)
	if err != nil {
		return "", err
	}
	defer unlock()

	// Another process may have refreshed the token during the wait.
	store, tokens, err := openTokens(dir)
	if err != nil {
		return "", signInIfMissing(err)
	}
	if c.fresh(tokens) {
		return tokens.AccessToken, nil
	}
	zohoClient, err := store.Client()
	if err != nil {
		return "", signInIfMissing(err)
	}

	dc, err := c.cfg.storedDataCenter(tokens.DataCenter)
	if err != nil {
		return "", err
	}

	now := c.cfg.Now()
	g, err := c.refresh(ctx, dc, zohoClient, tokens.RefreshToken)
	if err != nil {
		return "", err
	}
	tokens.AccessToken = g.AccessToken
	tokens.Expiry = now.Add(time.Duration(g.ExpiresIn) * time.Second)
	if g.RefreshToken != "" {
		tokens.RefreshToken = g.RefreshToken
	}
	if err := store.SaveTokens(tokens); err != nil {
		c.cfg.Warn(fmt.Sprintf("the new access token works for this command only: %v", err))
	}
	return tokens.AccessToken, nil
}

// DiscardToken removes a stored access token that the API rejected, so that the
// next command refreshes. It keeps a token that another process has since saved.
func (c *Credentials) DiscardToken(ctx context.Context, rejected string) error {
	if c.Source != StoredSignIn {
		return nil
	}
	dir, err := c.cfg.StoreDir()
	if err != nil {
		return err
	}
	unlock, err := lockStore(ctx, dir, c.lockTimeout)
	if err != nil {
		return err
	}
	defer unlock()

	store, tokens, err := openTokens(dir)
	if errors.Is(err, credstore.ErrNotFound) {
		return nil
	}
	if err != nil || tokens.AccessToken != rejected {
		return err
	}
	tokens.AccessToken, tokens.Expiry = "", time.Time{}
	return store.SaveTokens(tokens)
}

func (c *Credentials) fresh(t credstore.Tokens) bool {
	return request.CheckToken(t.AccessToken) == nil && c.cfg.Now().Add(expiryMargin).Before(t.Expiry)
}

func lockStore(ctx context.Context, dir string, timeout time.Duration) (unlock func() error, err error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	unlock, err = credstore.Lock(ctx, dir)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, errors.New("another zspr command is still using the stored sign-in: try again")
	}
	return unlock, err
}

func openTokens(dir string) (*credstore.Store, credstore.Tokens, error) {
	store, err := credstore.Open(dir)
	if err != nil {
		return nil, credstore.Tokens{}, err
	}
	tokens, err := store.Tokens()
	return store, tokens, err
}

func signInIfMissing(err error) error {
	if errors.Is(err, credstore.ErrNotFound) {
		return &SignInError{"not signed in: run zspr auth login, or set ZSPR_ACCESS_TOKEN"}
	}
	return err
}
