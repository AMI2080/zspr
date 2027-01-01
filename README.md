# zspr

A command-line tool for the Zoho Sprints API. It is in early development: `zspr api` sends requests, and `zspr auth` is a placeholder, so supply credentials through environment variables for now.

## Usage

```sh
zspr api zsapi/team/123/projects/ action=data index=1 range=25
```

Add `--dry-run` to preview a request without sending it. The preview hides the access token. Run `zspr api --help` for all options and examples.

| Variable | Purpose |
| --- | --- |
| `ZSPR_ACCESS_TOKEN` | Use this access token. It takes priority over all other credentials, and is never sent over plain HTTP except to loopback addresses. |
| `ZSPR_CLIENT_ID`, `ZSPR_CLIENT_SECRET`, `ZSPR_REFRESH_TOKEN` | Get a new access token on every run. Set all three. |
| `ZSPR_BASE_URL` | Override the API base URL for testing. Only `ZSPR_ACCESS_TOKEN` is sent to a custom URL. |
| `ZSPR_ACCOUNTS_URL` | Override the accounts URL for testing. Only loopback addresses are accepted. |

Zoho limits how often an access token can be requested. A job that makes many calls should get one token and pass it as `ZSPR_ACCESS_TOKEN`.

| Exit code | Meaning |
| --- | --- |
| `0` | Success. The response body is on `stdout`. |
| `1` | Connection, timeout, local storage, or other runtime failure. |
| `2` | Invalid usage or configuration. |
| `3` | The API returned an error or a redirect. |
| `4` | Credentials are missing or were rejected. |
| `130` | Cancelled with Ctrl+C. |

## Development

Requires Go 1.27.5 or later.

```sh
go test ./...
go vet ./...
go run ./cmd/zspr --help
```
