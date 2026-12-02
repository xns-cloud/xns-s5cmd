# Known Gaps — xns v0.1.0 (pre-alpha)

## Branch B Alpha Exception (RF-E10-1 resolved)

`xns auth login` in v0.1.0 uses **Branch B**: S3 IAM keys provided directly by the
operator (same workflow as `aws configure` against the rig).

Keys are obtained from the s3gateway admin API:
```
POST localhost:9101/admin/v1/credentials/create
```
(owner-auth via S3GW_LEGACY_* env; see s3gateway admin API docs).

**ES-2/GA target (Branch A):** `xns auth login` should auto-fetch credentials via
OIDC, eliminating the operator key-copy step entirely. This requires:
- A per-KC-user → admin-API auth bridge (KC JWT verified, then admin key minted)
- `relayer-native` Keycloak public client (PKCE loopback)
- `internal/auth/oidc.go` (deferred — Branch A only)

Branch A is the GA credential setup story. Branch B is the documented alpha exception.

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

## Branch A / ES-3 Billing-Card Deferred

`xns register` in v0.1.0 satisfies ES-3 **partially** (email-click only).
The billing-card verification step (E3 claim path integration) is deferred.
QA must not evaluate `xns register` against the billing-card standard.
