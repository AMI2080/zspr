package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/AMI2080/zspr/internal/credstore"
)

// Logout ends the stored sign-in.
type Logout struct{ cfg Config }

// NewLogout validates the configuration without using the credential store or
// the network. Its errors are configuration errors.
func NewLogout(cfg Config) (*Logout, error) {
	dc, err := cfg.DataCenters.Find("")
	if err == nil {
		_, err = newAccounts(cfg, dc)
	}
	return &Logout{cfg}, err
}

// Run revokes the refresh token and deletes the stored tokens. It keeps the
// client. signedOut is false if there was no sign-in.
//
// Once Run holds the lock it always tries to delete the tokens, even if ctx is
// cancelled. The error is context.Canceled only if they are deleted or if
// nothing was changed.
func (l *Logout) Run(ctx context.Context) (signedOut bool, err error) {
	if names := credentialVariables(l.cfg); len(names) > 0 {
		l.cfg.Warn("zspr auth logout does not affect these variables, and zspr api still uses them: " + strings.Join(names, ", "))
	}
	dir, err := l.cfg.StoreDir()
	if err != nil {
		return false, err
	}
	// The lock also covers the revocation, so a command that is waiting to
	// refresh finds no tokens, instead of saving new ones.
	unlock, err := lockStore(ctx, dir, defaultLockTimeout)
	if err != nil {
		return false, err
	}
	defer unlock()

	store, tokens, err := openTokens(dir)
	switch {
	case errors.Is(err, credstore.ErrNotFound):
		return false, nil
	case store == nil || errors.Is(err, credstore.ErrUnavailable):
		return false, err
	}
	// Unreadable tokens cannot be revoked, but they can still be deleted.
	revokeErr := err
	signInAt := "your Zoho accounts page"
	if revokeErr == nil {
		var dc DataCenter
		if dc, revokeErr = l.cfg.storedDataCenter(tokens.DataCenter); revokeErr == nil {
			signInAt = dc.Accounts
			revokeErr = l.revoke(ctx, dc, store, tokens.RefreshToken)
		}
		if revokeErr != nil && ctx.Err() != nil {
			revokeErr = ctx.Err()
		}
	}

	deleteErr := store.DeleteTokens()
	if revokeErr != nil {
		l.cfg.Warn("this sign-in may still be active at Zoho: to end it, sign in at " + signInAt +
			", open Sessions, then Connected Apps, and revoke the access of this app")
	}
	if deleteErr != nil {
		return false, fmt.Errorf("the tokens are still on this computer, in %s: %w", store, deleteErr)
	}
	if revokeErr != nil {
		return true, fmt.Errorf("the tokens were deleted from this computer, but not revoked at Zoho: %w", revokeErr)
	}
	return true, nil
}

// revoke follows https://www.zoho.com/developer/oauth/revoke-oauth-token.html.
func (l *Logout) revoke(ctx context.Context, dc DataCenter, store *credstore.Store, refreshToken string) error {
	zohoClient, err := store.Client()
	if err != nil {
		return err
	}
	server, err := newAccounts(l.cfg, dc)
	if err != nil {
		return err
	}
	r, err := server.postAs(ctx, &zohoClient, "/oauth/v2/revoke/token", url.Values{
		"token":      {refreshToken},
		"token_type": {"refresh_token"},
	})
	if err != nil {
		return err
	}
	// Zoho documents HTTP 400 for an invalid token, but also for a token of
	// another client, so the status alone does not prove that it is revoked.
	if r.errorName == "invalid_code" || r.errorName == "invalid_token" {
		return nil
	}
	// Zoho documents HTTP 200 for success, but not the body.
	if r.status == http.StatusOK && r.errorName == "" && len(bytes.TrimSpace(r.body)) == 0 {
		return nil
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := r.decode(&body); err != nil {
		return err
	}
	if r.status != http.StatusOK || body.Status != "" && !strings.EqualFold(body.Status, "success") {
		return errUnexpectedReply
	}
	return nil
}
