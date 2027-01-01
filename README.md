# zspr

A command-line tool for the Zoho Sprints API. It is in early development: `zspr api` sends requests with an access token you supply, and `zspr auth` is a placeholder.

## Usage

```sh
zspr api zsapi/team/123/projects/ action=data index=1 range=25
```

Add `--dry-run` to preview a request without sending it. The preview hides the access token. Run `zspr api --help` for all options and examples.

| Variable | Purpose |
| --- | --- |
| `ZSPR_ACCESS_TOKEN` | Access token for the request. Needed except on loopback addresses, and never sent over plain HTTP to another host. |
| `ZSPR_BASE_URL` | Override the API base URL for testing. |

| Exit code | Meaning |
| --- | --- |
| `0` | Success. The response body is on `stdout`. |
| `1` | Connection, timeout, or other runtime failure. |
| `2` | Invalid usage or configuration. |
| `3` | The API returned an error or a redirect. |
| `4` | The access token is missing or was rejected. |
| `130` | Cancelled with Ctrl+C. |

## Development

Requires Go 1.27.5 or later.

```sh
go test ./...
go vet ./...
go run ./cmd/zspr --help
```
