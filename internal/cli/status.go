package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"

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
			"they come from and what they are allowed to do.\n\n" +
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
			text, err := describe(creds, api, custom, checkErr)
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
func describe(creds *auth.Credentials, api string, custom bool, checkErr error) (string, error) {
	headline := "signed in; " + api + " accepted the access token"
	var coded *exitError
	switch {
	case errors.As(checkErr, &coded) && coded.code == exitAuth:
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
	var source string
	permissions := "Permissions:   unknown\n"
	switch creds.Source {
	case auth.AccessTokenEnv:
		source = "ZSPR_ACCESS_TOKEN"
	case auth.RefreshTokenEnv:
		source = "ZSPR_CLIENT_ID, ZSPR_CLIENT_SECRET, and ZSPR_REFRESH_TOKEN"
	default:
		status, err := creds.StoredStatus()
		if err != nil {
			return "", err
		}
		source = "stored sign-in\nStored in:     " + status.Location
		if len(status.Scopes) > 0 {
			permissions = describeScopes(status.Scopes)
		}
	}
	return "Status:        " + headline + "\n" +
		"Source:        " + source + "\n" +
		dataCenter +
		permissions, nil
}
