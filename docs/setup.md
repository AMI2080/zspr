# Set up and use `zspr`

`zspr` sends requests to Zoho Sprints from a terminal. Each person signs in with their own Zoho account, and the tool has the same permissions as that account.

## Before you start

You need:

- A Zoho account that uses Zoho Sprints. Every Zoho data center except China works: United States, Europe, India, Australia, Japan, Canada, Saudi Arabia, United Kingdom, United Arab Emirates, and Singapore.
- A terminal: **PowerShell** on Windows, or **Terminal** on macOS and Linux.

Copy the commands as they are. Replace example values, such as `123`, with your own.

## Install with one command

The command downloads the latest release, checks the file against `checksums.txt`, and installs `zspr`. If the check fails, it installs nothing. To update `zspr`, run the command again. You can read the script for [Windows](../install.ps1) or [macOS and Linux](../install.sh) first.

The addresses at `zspr.abdelrhman.net` lead to these scripts on GitHub. If one does not open, replace `https://zspr.abdelrhman.net/win` with `https://raw.githubusercontent.com/AMI2080/zspr/main/install.ps1`, or `https://zspr.abdelrhman.net/sh` with `https://raw.githubusercontent.com/AMI2080/zspr/main/install.sh`.

### With PowerShell on Windows

Open PowerShell and run:

```powershell
irm https://zspr.abdelrhman.net/win | iex
```

If you see `'irm' is not recognized`, you are in Command Prompt, not PowerShell. Run this there instead, then open a new window:

```bat
powershell -c "irm https://zspr.abdelrhman.net/win | iex"
```

This installs `zspr` for your Windows account. You do not need administrator rights.

Windows normally shows no SmartScreen warning this way, because the browser does not download the file. The file is still not digitally signed.

To install another release, such as a test version, give its name:

```powershell
& ([scriptblock]::Create((irm https://zspr.abdelrhman.net/win))) -Version v0.1.0
```

Or in Command Prompt:

```bat
powershell -c "& ([scriptblock]::Create((irm https://zspr.abdelrhman.net/win))) -Version v0.1.0"
```

### With Terminal on macOS or Linux

Open Terminal and run:

```bash
curl -fsSL https://zspr.abdelrhman.net/sh | sh
```

This installs `zspr` in `/usr/local/bin`. Enter your computer password if asked. On macOS, you normally see no Gatekeeper warning this way, because the browser does not download the file. The file is still not digitally signed.

To install another release, such as a test version, give its name:

```bash
curl -fsSL https://zspr.abdelrhman.net/sh | sh -s -- v0.1.0
```

If you cannot use `sudo`, choose a folder of your own that is in your `PATH`:

```bash
curl -fsSL https://zspr.abdelrhman.net/sh | ZSPR_INSTALL_DIR="$HOME/.local/bin" sh
```

On Linux, use either this command or the `.deb` or `.rpm` package from step 1, not both.

### Next step

Continue with [step 4](#4-sign-in). If the command does not work, start with step 1.

## 1. Download the tool

Open the [releases page](https://github.com/AMI2080/zspr/releases). Download `checksums.txt` and the file for your computer to your `Downloads` folder.

| Computer | File |
| --- | --- |
| Most Windows computers | `zspr_v0.1.0_windows_amd64.zip` |
| Windows with an ARM processor | `zspr_v0.1.0_windows_arm64.zip` |
| Mac with an Apple chip (M1 or later) | `zspr_v0.1.0_darwin_arm64.tar.gz` |
| Mac with an Intel processor | `zspr_v0.1.0_darwin_amd64.tar.gz` |
| Most Linux computers | `zspr_v0.1.0_linux_amd64.tar.gz` |
| Linux with an ARM processor | `zspr_v0.1.0_linux_arm64.tar.gz` |

To find your processor type:

- **Windows:** Open **Settings**, **System**, **About**. Read **System type**.
- **macOS:** Open the Apple menu, then **About This Mac**.
- **Linux:** Run `uname -m`. `x86_64` means `amd64`. `aarch64` means `arm64`.

If your file is different from the example, change the file name in the commands below.

## 2. Check the file

This check finds a file that was damaged or changed during download. It does not prove who published the file, so download only from the releases page above.

**Windows**

```powershell
cd "$HOME\Downloads"
$file = "zspr_v0.1.0_windows_amd64.zip"
$expected = (Select-String -Path checksums.txt -Pattern $file -SimpleMatch).Line.Split(" ")[0]
(Get-FileHash $file -Algorithm SHA256).Hash -eq $expected
```

The result must be `True`.

**macOS**

```bash
cd ~/Downloads
grep zspr_v0.1.0_darwin_arm64.tar.gz checksums.txt | shasum -a 256 -c -
```

**Linux**

```bash
cd ~/Downloads
grep zspr_v0.1.0_linux_amd64.tar.gz checksums.txt | sha256sum -c -
```

On macOS and Linux, the result must show `OK` after the file name.

If the check fails, do not run the file. Delete it and download it again. If it fails again, [report the problem](https://github.com/AMI2080/zspr/issues).

## 3. Install

### Windows

1. In your `Downloads` folder, right-click the ZIP file and select **Extract All**.
2. Open the new folder and double-click `zspr.exe`. If you see "Windows protected your PC", read [the security warning section](#if-you-see-a-security-warning).
3. Press Enter to install `zspr` for your Windows account. You do not need administrator rights.
4. Open a new PowerShell window. Use `zspr` only from there: a double-click only installs it.

To update `zspr`, repeat these steps with the new version. To remove it, run `zspr auth logout`, then delete the folder `%LOCALAPPDATA%\Programs\zspr`.

### macOS

1. In your `Downloads` folder, double-click the downloaded file to extract it.
2. Open the new folder and double-click `install.command`. If macOS blocks it, read [the security warning section](#if-you-see-a-security-warning).
3. Press Return, then enter your computer password if asked. You need an administrator account.
4. Open a new Terminal window and use `zspr` there.

To update `zspr`, repeat these steps with the new version. To remove it, run `zspr auth logout`, then `sudo rm /usr/local/bin/zspr`.

You can also install it with commands:

```bash
cd ~/Downloads
mkdir -p zspr-v0.1.0
tar -xzf zspr_v0.1.0_darwin_arm64.tar.gz -C zspr-v0.1.0
sudo mkdir -p /usr/local/bin
sudo install -m 755 zspr-v0.1.0/zspr /usr/local/bin/zspr
```

### Linux

On Ubuntu, Debian, Fedora, and similar systems, download the package for your computer instead of the `.tar.gz` file. It has the same name, but ends in `.deb` or `.rpm`. Double-click it to open your software installer. If nothing opens, run one of these commands:

```bash
cd ~/Downloads
sudo apt install ./zspr_v0.1.0_linux_amd64.deb   # Ubuntu and Debian
sudo dnf install ./zspr_v0.1.0_linux_amd64.rpm   # Fedora and Red Hat
```

To update `zspr`, install the new package the same way. To remove it, run `zspr auth logout`, then `sudo apt remove zspr` or `sudo dnf remove zspr`.

On other systems, use the `.tar.gz` file:

```bash
cd ~/Downloads
mkdir -p zspr-v0.1.0
tar -xzf zspr_v0.1.0_linux_amd64.tar.gz -C zspr-v0.1.0
sudo install -D -m 755 zspr-v0.1.0/zspr /usr/local/bin/zspr
```

`sudo` can ask for your computer password. The password does not appear while you type. This is normal.

### Check the installation

```text
zspr --version
zspr --help
```

The first command shows the version you downloaded. The second shows the list of commands.

### If you see a security warning

The current files are **not digitally signed**, so your computer can block them the first time. Continue only if you downloaded the file from the releases page and the check in step 2 passed.

- **Windows (SmartScreen):** You may see "Windows protected your PC". Select **More info**, then **Run anyway**, for this file only.
- **macOS (Gatekeeper):** You may see a message that Apple cannot check the app. Select **Done**. Open **System Settings**, then **Privacy & Security**, and select **Open Anyway**. Then open the file or run the command again, and confirm if asked. You may need to do this once for `install.command` and once for `zspr`.

Do not turn off SmartScreen or Gatekeeper for the whole computer. If you cannot allow the file, a company policy may block it. Contact your administrator.

## 4. Sign in

```text
zspr auth login
```

1. Choose the address that you see in the browser when you use Zoho, such as `zoho.com`. It can be different from your country. Each account works with only one.
2. Press Enter to keep the default permissions, which cannot delete anything. Or answer `y` to choose more.
3. The command shows a link and a code, then opens your browser. If the browser does not open, open the link yourself and enter the code.
4. Sign in to your Zoho account. Make sure the code in the browser matches the code in the terminal.
5. Read the requested permissions and accept them.
6. Return to the terminal and wait for the success message. Do not close the terminal before you see it.

The code works for a few minutes only. To open the link yourself, add `--no-browser` to the command. To skip the first question, add the code of your data center from section 7, such as `--data-center us`, or `-dc us` for short.

The tool keeps your sign-in details in the secure store of your system: Windows Credential Manager, macOS Keychain, or Linux Secret Service.

### Use your own Zoho client

Most people do not need this. A Zoho client identifies the app that asks for access, and each release of `zspr` includes one. Use your own if your company requires it, or if you built `zspr` from source. Section 8 explains how to create the client file.

**Windows**

```powershell
zspr auth login --client-file "$HOME\Downloads\zspr-client.json"
```

**macOS and Linux**

```bash
zspr auth login --client-file ~/Downloads/zspr-client.json
```

The tool remembers this client, so delete the file after you sign in. You need a new file only if the client secret changes. To go back to the client in the release, run `zspr auth login --built-in-client`.

### If no secure store is available

This can happen on some Linux computers. The best solution is to start a Secret Service provider and try again. The `--insecure-storage` option saves your sign-in details in a file in your user folder. The file is not encrypted. Use this option only if your administrator agrees, and add it each time you sign in.

## 5. Daily use

### List your workspaces

```text
zspr api zsapi/teams/
```

If you see your workspaces, the tool is ready.

### Check your sign-in

```text
zspr auth status
```

This asks Zoho Sprints if it accepts your sign-in. The first line of the result tells you:

- **signed in:** Everything works.
- **not signed in:** Run `zspr auth login`.
- **unknown:** The check failed, for example because you are offline. Your sign-in did not change. Read the message and try again later.

The command also shows where your sign-in details come from, the data center of your account, and a table of your permissions. If the details come from environment variables (see section 7), the permissions are unknown. The command does not show secrets or change anything in Zoho Sprints. Each check counts toward the limit of 30 requests per minute.

The tool renews the access token automatically, so you do not need to sign in every hour.

### Preview a request

Add `--dry-run` to see a request without sending it:

```text
zspr api zsapi/team/123/projects/ --method POST --form "name=Customer Portal" --form owner=456 --form projgroup=789 --dry-run
```

The preview shows the method, the full URL, and the data. It also works before you sign in. It hides your access token, but it shows the values you typed. Read them before you share the preview.

Always preview a request that is not a `GET` first. When you remove `--dry-run`, the tool sends the request and can change real data.

### Change data

The Zoho Sprints API documentation gives the method, the address, and the scope (permission) of each request. Put the JSON data in a file:

```text
zspr api zsapi/team/123/projects/456/testcases/789/ --method PATCH --json-file changes.json --dry-run
```

`PATCH` accepts `--json-file` or `--form`. `PUT` accepts only `--json-file`.

The default sign-in cannot delete anything, and does not include parts such as tests and objectives. To add them, run `zspr auth login` again and choose more permissions.

Changes to extension data also need `--if-match` with the `ETag` value from the last time you read the data. If someone changed the data after that, Zoho returns error `412` and changes nothing. Read the data again and use the new `ETag`.

### Sign out

```text
zspr auth logout
```

This cancels your sign-in at Zoho and removes the tokens from your computer. It keeps the client details for your next sign-in. If you see a warning that the sign-in may still be active at Zoho, open the address in the warning in your browser and sign in. Open **Sessions**, then **Connected Apps**, and revoke the access of this app.

If the message says that the tokens are still on your computer, run the command again.

## 6. Solve problems

Each command ends with an exit code. To see it, run one of these immediately after the command:

- PowerShell: `$LASTEXITCODE`
- macOS, Linux, and Git Bash: `echo $?`

| Code | Meaning | What to do |
| --- | --- | --- |
| `0` | Success. | Nothing. There is no output if the response is empty. |
| `1` | A connection, timeout, or local storage problem. | Read the message and check your connection. For any method except `GET`, look in Zoho Sprints before you try again. The request may have worked. |
| `2` | The command or its settings are not correct. | Read the message. Add `--help` to the command to see its options, for example `zspr api --help`. Write each field as `key=value`. |
| `3` | Zoho returned an error or a redirect. | Read the response. `403` can mean a missing permission. `7421` means too many requests: wait, then try again. |
| `4` | You need to sign in, your sign-in is no longer valid, or it lacks a scope (permission). | Follow the hint in the message. In most cases, run `zspr auth login`. |
| `130` | You cancelled with Ctrl+C. | For any method except `GET`, look in Zoho Sprints first. The request may have worked. Then run the command again when you are ready. |

The tool does not send a failed request again. Zoho Sprints allows 30 requests per minute.

### The browser shows `ERROR_invalid_code`

Your account is in another data center than the one you chose. Press Ctrl+C and run `zspr auth login` again. Choose the address that the browser showed next to the error, such as `zoho.com`.

### This version can no longer sign in

The Zoho client in your version was replaced. Download the [latest version](https://github.com/AMI2080/zspr/releases/latest), install it again, and run `zspr auth login`. You can also use your own Zoho client.

### The computer cannot find `zspr`

Close the terminal and open it again. If this does not help, repeat step 3.

### Your sign-in lacks a scope

This happens when you delete something or use a part of Zoho Sprints that the default scopes do not cover, such as epics or expenses. The [Zoho Sprints API documentation](https://sprints.zoho.com/apidoc.html) shows the scope for each request.

Run `zspr auth login` again and answer `y` to "Do you need more permissions?". Your answers add to the default permissions of that sign-in only, so give them again the next time you sign in.

To get every permission without these questions, add `--all-scopes`. This includes deleting data, so use it only if you need it:

```text
zspr auth login --all-scopes
```

To choose the exact scopes, use `--scope` instead. It replaces all default scopes, so repeat the option for every scope you need:

```text
zspr auth login --scope ZohoSprints.teams.READ --scope ZohoSprints.epic.READ
```

### Git Bash changes the request path

In Git Bash, do not start the path with `/`. Git Bash can change it to a Windows file path.

```bash
# Correct
zspr api zsapi/teams/

# Do not use in Git Bash
zspr api /zsapi/teams/
```

### Arabic text is not readable in PowerShell 5.1

This can happen when you send the output to another command or save it to a file. First, run this in the same window:

```powershell
$utf8 = New-Object System.Text.UTF8Encoding $false
[Console]::OutputEncoding = $utf8
$OutputEncoding = $utf8
```

Then save the output:

```powershell
zspr api zsapi/teams/ | Out-File teams.json -Encoding utf8
```

The setting applies to the current window only. In PowerShell 5.1, do not use `>` if another program will read the file, because it saves UTF-16 text. `Out-File` adds a hidden marker (BOM) at the start of the file, and some programs do not accept it. PowerShell 7 does not add this marker.

## 7. Automation

This section is for CI jobs and scripts that run without a person. In these jobs, set environment variables instead of signing in with a browser.

| Variable | Use |
| --- | --- |
| `ZSPR_ACCESS_TOKEN` | An access token to use directly. It has priority over all other sign-in details. The tool does not renew it. |
| `ZSPR_CLIENT_ID`, `ZSPR_CLIENT_SECRET`, `ZSPR_REFRESH_TOKEN` | Get an access token without a saved sign-in. Set all three together. |
| `ZSPR_DATA_CENTER` | Set the data center of the account for the variables above: `us`, `eu`, `in`, `au`, `jp`, `ca`, `sa`, `uk`, `ae`, or `sg`. The default is `sa`. |
| `ZSPR_BASE_URL` | Change the API address, for testing only. The tool sends only `ZSPR_ACCESS_TOKEN` to this address. |
| `ZSPR_ACCOUNTS_URL` | Change the accounts address, for testing on the same computer only. |

- Keep the values in the secret store of your CI system. Do not write them in scripts or commands.
- An access token works for one hour.
- Zoho allows 10 access token requests in 10 minutes. With the three variables, the tool does not keep the access token between commands. If a job sends many requests, get one access token and set it as `ZSPR_ACCESS_TOKEN`.

## 8. For administrators

The first three parts are for a company that uses its own Zoho client. If your team uses the client in the release, skip them.

### Create the client

1. Open the Zoho API console and follow [Zoho's client registration guide](https://www.zoho.com/accounts/protocol/oauth-setup.html).
2. Choose the **Non-browser** client type. Enter a client name and a homepage URL. This type does not need a redirect URI.
3. If some accounts belong to another data center, open the **Settings** tab and enable those data centers. Select **Use the same OAuth credentials for all data centers**, because the tool uses one secret. See [Zoho's data center guide](https://www.zoho.com/accounts/protocol/oauth/multi-dc.html).
4. Copy the client ID and client secret from the **Client Secret** tab to a file named `zspr-client.json`:

   ```json
   { "client_id": "...", "client_secret": "..." }
   ```

   If you created the client outside Saudi Arabia, add the code of its data center from section 7, such as `"data_center": "eu"`.

5. Put the file in the company's password manager. Give access only to people who need it. Delete your local copy.

Names in the Zoho console can be different. 
### Change the secret

The whole team shares one secret, so a change affects everyone. Change it if it leaks, or when your company policy requires it.

1. Choose a time and tell the team.
2. Create a new secret for the client in the Zoho API console.
3. Replace the file in the password manager.
4. Ask each person to download the new file, run `zspr auth login --client-file ...`, and delete the file.
5. Update `ZSPR_CLIENT_SECRET` in your automation systems.

Name one main administrator and one backup for the client.

### Sign-in limit

Zoho allows 20 active refresh tokens for each user and client. After that, Zoho cancels the oldest one, and the user may need to sign in again on an older computer.

### Publish a release

Maintainers need a Zoho client for the releases. Use a separate client that is not used for anything else, because anyone can extract its secret from the downloaded files. The secret alone does not give access to an account, but someone could use it to pretend to be `zspr`.

1. Create the client in the Saudi Arabia console, as described above, and enable every data center. You do not need the file.
2. In the GitHub repository, open **Settings**, **Secrets and variables**, **Actions**.
3. Add `ZSPR_RELEASE_CLIENT_ID` and `ZSPR_RELEASE_CLIENT_SECRET`. The release stops if one is missing.

To replace the client, publish a release with the new one first. Delete the old client later, when most people have updated. Until then, existing sign-ins continue to work. After that, older versions ask the user to download the latest one.
