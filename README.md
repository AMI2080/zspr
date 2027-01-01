# zspr

A command-line tool for the Zoho Sprints API. It is in early development: `zspr api` can preview requests but not send them yet, and `zspr auth` is a placeholder.

## Usage

```sh
zspr api zsapi/team/123/projects/ action=data index=1 range=25 --dry-run
```

The preview makes no network calls and hides the access token. Run `zspr api --help` for all options and examples.

| Variable | Purpose |
| --- | --- |
| `ZSPR_ACCESS_TOKEN` | Access token for the request. It requires HTTPS, except on loopback addresses. |
| `ZSPR_BASE_URL` | Override the API base URL for testing. |

## Development

Requires Go 1.27.5 or later.

```sh
go test ./...
go vet ./...
go run ./cmd/zspr --help
```
