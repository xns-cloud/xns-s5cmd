# xns — the command-line tool for XNS storage

`xns` stores and fetches your files on [XNS](https://xns.tech) object storage
through your Relayer. It speaks S3, so it copies, lists, syncs and removes
objects like any S3 tool, and it adds the XNS steps around them: creating an
account, signing in with the keys from your Relayer dashboard, and connecting
Claude Desktop. Every command can print JSON for scripts. `xns` has been run
against a Relayer.

## Install

### Download

Downloads come from `releases.xns.tech`, one file per platform, each with a
`.sha256` checksum file beside it:

| Platform | File | Checksum |
|----------|------|----------|
| Linux, Intel/AMD (linux-amd64) | https://releases.xns.tech/xns-cli/release/linux-amd64/xns | https://releases.xns.tech/xns-cli/release/linux-amd64/xns.sha256 |
| Linux, ARM (linux-arm64) | https://releases.xns.tech/xns-cli/release/linux-arm64/xns | https://releases.xns.tech/xns-cli/release/linux-arm64/xns.sha256 |
| macOS, Intel (darwin-amd64) | https://releases.xns.tech/xns-cli/release/darwin-amd64/xns | https://releases.xns.tech/xns-cli/release/darwin-amd64/xns.sha256 |
| macOS, Apple silicon (darwin-arm64) | https://releases.xns.tech/xns-cli/release/darwin-arm64/xns | https://releases.xns.tech/xns-cli/release/darwin-arm64/xns.sha256 |
| Windows, Intel/AMD (windows-amd64) | https://releases.xns.tech/xns-cli/release/windows-amd64/xns.exe | https://releases.xns.tech/xns-cli/release/windows-amd64/xns.exe.sha256 |

On Linux, download the file and its checksum into the same folder, check it,
and make it runnable (use `linux-arm64` in both addresses on ARM):

```bash
curl -fLO https://releases.xns.tech/xns-cli/release/linux-amd64/xns
curl -fLO https://releases.xns.tech/xns-cli/release/linux-amd64/xns.sha256
sha256sum -c xns.sha256
chmod +x xns
./xns version
```

On macOS, the same with `shasum` (use `darwin-amd64` in both addresses on an
Intel Mac):

```bash
curl -fLO https://releases.xns.tech/xns-cli/release/darwin-arm64/xns
curl -fLO https://releases.xns.tech/xns-cli/release/darwin-arm64/xns.sha256
shasum -a 256 -c xns.sha256
chmod +x xns
xattr -d com.apple.quarantine ./xns 2>/dev/null || true
./xns version
```

Both macOS files are not signed yet, so macOS blocks them on first run when
they were downloaded with a browser. The `xattr` line above clears the block
a browser download sets and does nothing otherwise (or right-click the file
in Finder and choose Open). See [KNOWN-GAP.md](KNOWN-GAP.md).

On Windows, in a Command Prompt or PowerShell, download both files, print the
file's checksum and compare it with the hex at the start of `xns.exe.sha256`;
they must match. The Windows file is signed.

```bat
curl.exe -fLO https://releases.xns.tech/xns-cli/release/windows-amd64/xns.exe
curl.exe -fLO https://releases.xns.tech/xns-cli/release/windows-amd64/xns.exe.sha256
certutil -hashfile xns.exe SHA256
type xns.exe.sha256
.\xns.exe version
```

Move the file to a folder on your `PATH` to run it as `xns` from anywhere.
`xns version` prints the release and the build commit, e.g. `v0.3.0-1a2b3c4`.

### From source

With Go 1.20 or newer:

```bash
go install gitlab.com/scpcorp/xns-cli/cmd/xns@master
```

This puts a program named `xns` in your Go bin folder (`go env GOPATH`/bin
unless `GOBIN` is set).

## Quick Start

### 1. Configure credentials

**Get keys.** Open your Relayer dashboard, go to Identity & Access, then
Users, then Create User. The dashboard shows the new access key and secret
key once; keep the secret key somewhere safe.

**Sign in.** Give `xns` your Relayer's S3 address and the access key; the
secret key is asked for without echo:

```bash
xns auth login --endpoint <your Relayer address> --access-key <your access key>
Secret key:
```

In a script, pipe the secret key in from a variable with `--secret-key-stdin`
(the first line is read), or set `AWS_SECRET_ACCESS_KEY`, which is read
without asking:

```bash
printf '%s\n' "$SECRET" | xns auth login --endpoint <your Relayer address> --access-key <your access key> --secret-key-stdin
```

Without `--access-key`, `xns auth login` signs in with a Muse token from the
dashboard instead (by prompt, `--muse-token-stdin` or `XNS_MUSE_TOKEN`); the
token is used once to fetch your keys and is not saved.

An explicit port in the address always wins. Without one, a bare hostname or
`http://` address gets `:9000` and an `https://` address gets `:9443`. The
sign-in message shows the address that was saved.

Keys are saved to `~/.xns/credentials` (readable by your user only). Use
`--profile <name>` to keep several Relayers side by side (the latest sign-in
becomes the active profile) and `--credentials-file <path>` to use another
file; storage commands accept both options. Storage commands also read
`AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, and skip the saved profile
(and its endpoint) when `AWS_ACCESS_KEY_ID` is set, unless `--profile` or
`--credentials-file` is given; unset it to use what `xns auth login` saved.

### 2. First upload

```bash
xns mb s3://my-bucket                # make a bucket
xns cp ./file.txt s3://my-bucket/    # upload
xns ls s3://my-bucket/               # list what is there
```

### 3. Sign up

To create an XNS account:

```bash
xns register --endpoint https://console.xns.tech --email you@example.com --first-name Alice --last-name Example
```

The password is asked for twice without echo. In a script, pipe it in from a
variable with `--password-stdin`, or set `XNS_PASSWORD`:

```bash
printf '%s\n' "$XNS_NEW_PASSWORD" | xns register --endpoint https://console.xns.tech --email you@example.com --password-stdin
```

`xns register` sends a confirmation email and waits for you to click it. It
saves no keys; when the email is confirmed it prints:

```text
Account created. No keys were saved. To get keys, open your Relayer dashboard, go to Identity & Access, Users, Create User, then run: xns auth login --endpoint <your Relayer address> --access-key <your access key>
```

### 4. Claude Desktop

```bash
xns mcp install
```

Adds the XNS storage tools to Claude Desktop's config
(`~/Library/Application Support/Claude/claude_desktop_config.json` on macOS,
`%APPDATA%\Claude\claude_desktop_config.json` on Windows,
`~/.config/claude/mcp.json` on Linux), keeping everything else in it:

```json
{
  "mcpServers": {
    "relayer": {
      "command": "npx",
      "args": ["@xns-cloud/relayer-mcp@latest"]
    }
  }
}
```

Requires Node.js 24 or newer. `--print-config` prints the block without
writing it.

## Commands

| Command | What it does |
|---------|--------------|
| `xns register` | create an XNS account |
| `xns auth login` | sign in and save keys |
| `xns auth status` | show the signed-in identity and the Relayer address |
| `xns auth whoami` | the same as `xns auth status` |
| `xns mcp install` | connect Claude Desktop |
| `xns ls` | list buckets and objects |
| `xns cp` | copy files and objects |
| `xns rm` | remove objects |
| `xns mv` | move or rename objects |
| `xns mb` | make a bucket |
| `xns rb` | remove a bucket |
| `xns du` | show how much space objects use |
| `xns cat` | print an object's content |
| `xns pipe` | upload standard input to an object |
| `xns run` | run a file of commands in parallel |
| `xns sync` | copy only what changed between a folder and a bucket |
| `xns version` | print the version |
| `xns bucket-version` | show or set bucket versioning |
| `xns presign` | print a time-limited link to an object |
| `xns head` | print an object's metadata |

The global `--json` option prints command messages as JSON for scripts; `xns cat` still writes the object's content unchanged:

```bash
xns --json ls s3://my-bucket/
```

`xns <command> --help` shows each command's options and examples.

Encryption: `--sse AES256` on `cp`, `mv`, `sync` and `pipe` asks the Relayer
to encrypt uploaded objects. `AES256` is the only value, and `--sse` cannot
be used when copying from one bucket to another. A refused command sends
nothing and prints one line on standard error, in the same form as every
error:

```text
ERROR "<full command line>": --sse accepts only AES256.
```

## `~/.xns/credentials` format

```json
{
  "version": 1,
  "profiles": {
    "default": {
      "endpoint": "http://relayer.example.com:9000",
      "access_key_id": "XNSAK1A2B3C4D5E6F7G8",
      "secret_access_key": "wJalr...",
      "cost_center_id": "cc-...",
      "muse_token": ""
    }
  },
  "active_profile": "default"
}
```

## More

- [KNOWN-GAP.md](KNOWN-GAP.md) — what `xns` does not do yet.
- [CONTRIBUTING.md](CONTRIBUTING.md) — building, testing and sending changes.
- [SECURITY.md](SECURITY.md) — report a vulnerability privately.

## License

MIT. `xns` is built on s5cmd (MIT); see [LICENSE](LICENSE) and [NOTICE](NOTICE).
