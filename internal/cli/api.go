package cli

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AMI2080/zspr/internal/request"
)

const defaultBaseURL = "https://sprintsapi.zoho.sa"

const apiExamples = `  # List workspaces
  zspr api zsapi/teams/

  # GET with query arguments
  zspr api zsapi/team/123/projects/ action=data index=1 range=25

  # GET with a query already in the endpoint
  zspr api 'zsapi/team/123/projects/?action=data&index=1&range=25'

  # Create a project
  zspr api zsapi/team/123/projects/ --method POST --form 'name=Customer Portal' --form owner=456 --form projgroup=789

  # Preview a delete
  zspr api zsapi/team/123/tag/456/ --method DELETE --dry-run`

func newAPICommand(getenv func(string) string) *cobra.Command {
	var (
		spec     request.Spec
		jsonFile string
		dryRun   bool
	)
	cmd := &cobra.Command{
		Use:   "api <endpoint> [key=value ...]",
		Short: "Preview an API request (sending is not implemented yet)",
		Long: "Preview an API request. Sending is not implemented yet, so use --dry-run.\n\n" +
			"key=value arguments are query parameters for every method. Leave out the\n" +
			"endpoint's leading slash, because Git Bash can rewrite it as a file path.",
		Example: apiExamples,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec.Endpoint, spec.Query = args[0], args[1:]
			// An explicitly empty path is a mistake, not a request without a body.
			if cmd.Flags().Changed("json-file") {
				spec.Body.JSONFile = &jsonFile
			}
			req, err := buildRequest(spec, getenv)
			if err != nil {
				return err
			}
			if !dryRun {
				return &exitError{exitRuntime, errors.New("sending requests is not implemented yet: use --dry-run to preview")}
			}
			if err := req.Preview(cmd.OutOrStdout()); err != nil {
				return &exitError{exitRuntime, fmt.Errorf("write preview: %w", err)}
			}
			return nil
		},
	}

	flags := cmd.Flags()
	flags.SortFlags = false
	flags.StringVarP(&spec.Method, "method", "X", http.MethodGet, "`method`: GET, POST, or DELETE")
	// StringArray, unlike StringSlice, keeps commas in values.
	flags.StringArrayVar(&spec.Body.Form, "form", nil, "add a URL-encoded form field, as `key=value`; repeatable")
	flags.StringArrayVar(&spec.Body.Multipart, "multipart", nil, "add a multipart text field, as `key=value`; repeatable")
	flags.StringVar(&jsonFile, "json-file", "", "read a JSON request body from the file at `path`")
	flags.BoolVar(&spec.Raw, "raw", false, "request Zoho's native response format")
	flags.BoolVar(&dryRun, "dry-run", false, "preview the request without sending it")
	return cmd
}

// buildRequest completes spec from the environment. Its errors are all usage or
// configuration errors.
func buildRequest(spec request.Spec, getenv func(string) string) (*request.Request, error) {
	spec.BaseURL = getenv("ZSPR_BASE_URL")
	if spec.BaseURL == "" {
		spec.BaseURL = defaultBaseURL
	}
	req, err := request.Build(spec)
	if err != nil {
		return nil, err
	}
	if token := strings.TrimSpace(getenv("ZSPR_ACCESS_TOKEN")); token != "" {
		if err := req.SetToken(token); err != nil {
			return nil, fmt.Errorf("ZSPR_ACCESS_TOKEN: %w", err)
		}
	}
	return req, nil
}
