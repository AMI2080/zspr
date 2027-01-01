package auth

import (
	"context"
	"fmt"
	"net/url"

	"github.com/AMI2080/zspr/internal/credstore"
)

// refresh asks the accounts server for a new access token.
func (c *Credentials) refresh(ctx context.Context, zc credstore.Client, refreshToken string) (grant, error) {
	r, err := c.accounts.post(ctx, "/oauth/v2/token", url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {zc.ID},
		"client_secret": {zc.Secret},
		"refresh_token": {refreshToken},
	})
	if err != nil {
		return grant{}, fmt.Errorf("refresh the access token: %w", err)
	}

	rejected := "the sign-in is no longer valid (invalid_code): run zspr auth login"
	fixClient := loginWithClientFile
	if c.Source == RefreshTokenEnv {
		rejected = "Zoho rejected the refresh token (invalid_code): sign in again and replace ZSPR_REFRESH_TOKEN"
		fixClient = "replace ZSPR_CLIENT_ID and ZSPR_CLIENT_SECRET"
	}
	if !r.throttled() {
		if r.errorName == "invalid_code" {
			return grant{}, &SignInError{rejected}
		}
		if err := r.clientError(fixClient); err != nil {
			return grant{}, err
		}
	}
	g, err := r.grant()
	if err != nil {
		return grant{}, fmt.Errorf("refresh the access token: %w", err)
	}
	return g, nil
}
