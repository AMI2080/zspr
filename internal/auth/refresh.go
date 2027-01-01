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

	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/request"
)

// grant is a successful token response.
type grant struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"` // Not expected after a refresh.
	ExpiresIn    int64  `json:"expires_in"`    // In seconds.
}

// refresh asks the accounts server for a new access token. Its errors never
// contain the response body, which could repeat secrets.
func (c *Credentials) refresh(ctx context.Context, zc credstore.Client, refreshToken string) (grant, error) {
	// Zoho documents these as query parameters. A body keeps them out of URLs;
	// the live verification must still confirm that Zoho accepts it.
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {zc.ID},
		"client_secret": {zc.Secret},
		"refresh_token": {refreshToken},
	}
	endpoint := c.accounts.JoinPath("/oauth/v2/token").String()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return grant{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", c.cfg.UserAgent)

	resp, err := c.cfg.HTTP.Send(req)
	if err != nil {
		return grant{}, fmt.Errorf("refresh the access token: %w", err)
	}

	var result struct {
		grant
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	jsonErr := json.Unmarshal(resp.Body, &result)
	// Zoho can report an error with any HTTP status, including 200.
	if resp.StatusCode == http.StatusTooManyRequests || jsonErr == nil && result.Error != "" {
		return grant{}, c.refreshError(resp.StatusCode, result.Error, result.Description)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return grant{}, fmt.Errorf("refresh the access token: the accounts server returned HTTP %d", resp.StatusCode)
	}
	if jsonErr != nil || result.ExpiresIn <= 0 || request.CheckToken(result.AccessToken) != nil {
		return grant{}, errors.New("refresh the access token: the accounts server sent an unexpected response")
	}
	return result.grant, nil
}

// refreshError explains an error that Zoho named.
func (c *Credentials) refreshError(status int, name, description string) error {
	throttled := name == "Access Denied" && strings.Contains(strings.ToLower(description), "too many requests")
	if status == http.StatusTooManyRequests || throttled {
		return errors.New("Zoho is limiting access token requests: wait a few minutes, then try again")
	}

	fromEnv := c.Source == RefreshTokenEnv
	switch name {
	case "invalid_code":
		if fromEnv {
			return &SignInError{"Zoho rejected the refresh token (invalid_code): sign in again and replace ZSPR_REFRESH_TOKEN"}
		}
		return &SignInError{"the sign-in is no longer valid (invalid_code): run zspr auth login"}
	case "invalid_client", "invalid_client_secret":
		action := "then run zspr auth login --client-file <path>"
		if fromEnv {
			action = "then replace ZSPR_CLIENT_ID and ZSPR_CLIENT_SECRET"
		}
		return &SignInError{fmt.Sprintf("Zoho rejected the client (%s): get a current client file from your administrator, %s", name, action)}
	default:
		return fmt.Errorf("refresh the access token: the accounts server reported %s", printableName(name))
	}
}

// errorName has no digits or punctuation, so it cannot match a Zoho token or
// client secret that a server repeats.
var errorName = regexp.MustCompile(`^[A-Za-z_ ]{1,40}$`)

func printableName(name string) string {
	if errorName.MatchString(name) {
		return fmt.Sprintf("%q", name)
	}
	return "an unknown error"
}
