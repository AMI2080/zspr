package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/AMI2080/zspr/internal/auth"
	"github.com/AMI2080/zspr/internal/request"
)

// statusEndpoint lists workspaces. It needs no IDs, and its scope is one of the
// default ones. Zoho documents no Sprints endpoint without a scope.
const statusEndpoint = "zsapi/teams/"

func newStatusCommand(s settings) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Check the credentials that zspr api uses",
		Long: "Ask Zoho Sprints whether it accepts the credentials that zspr api uses. Show where\n" +
			"they come from, their scopes, and when the access token expires.\n\n" +
			"This sends one request that only reads, and gets a new access token if needed. It\n" +
			"never shows secrets or the response.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			req, creds, err := prepare(cmd, s, request.Spec{Method: http.MethodGet, Endpoint: statusEndpoint})
			if err != nil {
				return err
			}
			switch creds.Source {
			case auth.NoSource:
				return &exitError{exitAuth, errNoTokenForCustomURL}
			case auth.StoredSignIn:
				// Without a sign-in there is nothing to check.
				if _, err := creds.StoredStatus(); err != nil {
					return runtimeError(cmd.Context(), err)
				}
			}

			checkErr := checkAccess(cmd, s, req, creds)
			if cmd.Context().Err() != nil {
				return checkErr
			}
			api, custom := "Zoho Sprints", !s.dataCenters.HasAPI(req.Origin())
			if custom {
				api = req.Origin()
			}
			text, err := describe(creds, api, custom, checkErr, s.now())
			if err != nil {
				return runtimeError(cmd.Context(), err)
			}
			if _, err := io.WriteString(cmd.OutOrStdout(), text); err != nil {
				return &exitError{exitRuntime, fmt.Errorf("write status: %w", err)}
			}
			return checkErr
		},
	}
}

// checkAccess returns nil if the API accepts the access token. Unlike zspr api,
// it can safely send its request again, so it replaces a rejected stored token
// once to find out whether the sign-in itself still works.
func checkAccess(cmd *cobra.Command, s settings, req *request.Request, creds *auth.Credentials) error {
	ctx := cmd.Context()
	for retried := false; ; retried = true {
		token, err := attachToken(ctx, req, creds)
		if err != nil {
			return runtimeError(ctx, err)
		}
		httpReq, err := req.HTTPRequest(ctx)
		if err != nil {
			return runtimeError(ctx, err)
		}
		resp, err := s.http.Send(httpReq)
		if err != nil {
			return runtimeError(ctx, err)
		}
		if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
			return nil
		}
		switch rejected := rejectionOf(resp); {
		case rejected == scopeRejected:
			return nil // The API knows the scopes only of a token that it accepts.
		case rejected == notRejected || creds.Source != auth.StoredSignIn:
			return apiError(resp, token, creds.Source)
		case retried:
			return &exitError{exitAuth, errors.New("the API also rejected a new access token: run zspr auth login")}
		}
		if err := creds.DiscardToken(ctx, token); err != nil {
			return runtimeError(ctx, fmt.Errorf("replace the rejected access token: %w", err))
		}
	}
}

// describe returns the status after a check of api that ended with checkErr. A
// custom address is in no data center.
func describe(creds *auth.Credentials, api string, custom bool, checkErr error, now time.Time) (string, error) {
	headline := "signed in; " + api + " accepted the access token"
	var coded *exitError
	rejected := errors.As(checkErr, &coded) && coded.code == exitAuth
	switch {
	case rejected:
		headline = "not signed in; the credentials were rejected"
	case checkErr != nil:
		headline = "unknown; the check failed"
	}

	var dataCenter string
	if !custom {
		dc, err := creds.DataCenter()
		if err != nil {
			return "", err
		}
		dataCenter = "Data center:   " + dc.Name + " (" + dc.Code + ")\n"
	}
	var source, token string
	scopes := "unknown"
	switch creds.Source {
	case auth.AccessTokenEnv:
		source, token = "ZSPR_ACCESS_TOKEN", "expiry unknown"
	case auth.RefreshTokenEnv:
		source, token = "ZSPR_CLIENT_ID, ZSPR_CLIENT_SECRET, and ZSPR_REFRESH_TOKEN", "expiry unknown; each command gets a new one"
	default:
		// Read it again, because the check can replace the token.
		status, err := creds.StoredStatus()
		if err != nil {
			return "", err
		}
		source = "stored sign-in\nStored in:     " + status.Location
		if len(status.Scopes) > 0 {
			scopes = describeScopes(status.Scopes)
		}
		token = describeToken(status, now, !rejected)
	}
	return "Status:        " + headline + "\n" +
		"Source:        " + source + "\n" +
		dataCenter +
		"Scopes:        " + scopes + "\n" +
		"Access token:  " + token + "\n", nil
}

func describeScopes(scopes []string) string {
	lines := make([]string, len(scopes))
	for i, scope := range scopes {
		lines[i] = scope
		if request.CheckToken(scope) != nil {
			lines[i] = fmt.Sprintf("%q", scope) // It came from a server, so keep it off the terminal as it is.
		}
	}
	return strings.Join(lines, "\n               ")
}

// describeToken says what happens next only if the sign-in can still renew the
// token.
func describeToken(status auth.Status, now time.Time, renewable bool) string {
	expiry := status.Expiry.Local().Format("2006-01-02 15:04:05 -07:00")
	var text, next string
	switch {
	case status.Expiry.IsZero():
		text, next = "none", "; zspr api will get one automatically"
	case status.Fresh:
		return "valid until " + expiry
	case now.Before(status.Expiry):
		text, next = "expires at "+expiry, "; zspr api will renew it automatically"
	default:
		text, next = "expired at "+expiry, "; zspr api will renew it automatically"
	}
	if !renewable {
		return text
	}
	return text + next
}
