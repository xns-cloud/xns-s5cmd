# Known gaps — xns

## No browser sign-in

`xns auth login` does not open a browser to sign you in. Keys come from your
Relayer dashboard: open Identity & Access, then Users, then Create User, and
give the access key to `xns auth login`; the secret key is asked for without
echo. See the [README](README.md#1-configure-credentials).

## macOS Gatekeeper (darwin-amd64 and darwin-arm64)

Both macOS files, darwin-amd64 (Intel) and darwin-arm64 (Apple silicon), are
**unsigned** until they are signed and notarized. On first run macOS
Gatekeeper will quarantine the file:

> "xns" cannot be opened because Apple cannot check it for malicious software.

**Workaround:**
```bash
xattr -d com.apple.quarantine ./xns
```
Or right-click → Open in Finder.

## Release files

Each release is published on `releases.xns.tech` for five platforms, all five
together: linux-amd64, linux-arm64, darwin-amd64, darwin-arm64 and
windows-amd64. The Windows file (`xns.exe`) is signed. Each file has a
`.sha256` checksum file beside it.

## Sign-up

`xns register` confirms your email address only; it does not ask for a
payment card.

---

`xns` is built on s5cmd (MIT); see [LICENSE](LICENSE) and [NOTICE](NOTICE).
