# zspr

A command-line tool for the Zoho Sprints API. It is an independent project, not a Zoho product.

## Install

Run one command. It checks the checksum of the download before it installs anything.

On Windows, in PowerShell:

```powershell
irm https://zspr.abdelrhman.net/win | iex
```

Or in Command Prompt:

```bat
powershell -c "irm https://zspr.abdelrhman.net/win | iex"
```

On macOS or Linux, in Terminal:

```sh
curl -fsSL https://zspr.abdelrhman.net/sh | sh
```

Or download the file for your computer from the [latest release](https://github.com/AMI2080/zspr/releases/latest). The [setup guide](docs/setup.md) explains each step for Windows, macOS, and Linux.

## Usage

Sign in from the browser with a Zoho account from any data center except China:

```sh
zspr auth login
```

The command asks for the data center of your account. To skip this question, add for example `--data-center us`, or `-dc us` for short. It also asks if you need more permissions than the default ones, which cannot delete anything.

Releases include a Zoho client for this. Builds from source do not, so pass your own the first time with `zspr auth login --client-file ./zspr-client.json`. The [setup guide](docs/setup.md#use-your-own-zoho-client) explains how to create one.

The credentials are kept in Windows Credential Manager, macOS Keychain, or Linux Secret Service. Run `zspr auth login --help` for other options.

`zspr auth status` asks Zoho Sprints whether it accepts your credentials, and shows where they come from and when the access token expires. `zspr auth logout` revokes the sign-in and deletes its tokens from your computer.

Then send requests:

```sh
zspr api zsapi/team/123/projects/ action=data index=1 range=25
```

Add `--dry-run` to preview a request without sending it. The preview hides the access token. Run `zspr api --help` for all options and examples.

Scripts can use environment variables instead of signing in:

| Variable | Purpose |
| --- | --- |
| `ZSPR_ACCESS_TOKEN` | Use this access token. It takes priority over all other credentials, and is never sent over plain HTTP except to loopback addresses. |
| `ZSPR_CLIENT_ID`, `ZSPR_CLIENT_SECRET`, `ZSPR_REFRESH_TOKEN` | Get a new access token on every run. Set all three. |
| `ZSPR_DATA_CENTER` | Set the data center of the account for the variables above: `us`, `eu`, `in`, `au`, `jp`, `ca`, `sa`, `uk`, `ae`, or `sg`. The default is `sa`. A stored sign-in does not need it. |
| `ZSPR_BASE_URL` | Override the API base URL for testing. Only `ZSPR_ACCESS_TOKEN` is sent to a custom URL. |
| `ZSPR_ACCOUNTS_URL` | Override the accounts URL for testing. Only loopback addresses are accepted. |

Zoho limits how often an access token can be requested. A job that makes many calls should get one token and pass it as `ZSPR_ACCESS_TOKEN`.

| Exit code | Meaning |
| --- | --- |
| `0` | Success. The response body is on `stdout`. |
| `1` | Connection, timeout, local storage, or other runtime failure. |
| `2` | Invalid usage or configuration. |
| `3` | The API returned an error or a redirect. |
| `4` | Credentials are missing, were rejected, or lack a scope. |
| `130` | Cancelled with Ctrl+C. |

## Development

Requires Go 1.27.5 or later.

```sh
go test ./...
go vet ./...
go run ./cmd/zspr --help
```

## License

[MIT](LICENSE). Releases also include the software listed in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).
