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

## darwin-arm64 Gatekeeper (RF-E10-4)

The darwin-arm64 binary released via CI is **unsigned** (code signing deferred
post-alpha). On first run macOS Gatekeeper will quarantine the binary:

> "xns" cannot be opened because Apple cannot check it for malicious software.

**Workaround:**
```bash
xattr -d com.apple.quarantine ./xns
```
Or right-click → Open in Finder.

Code signing is planned before GA release.

## AC-12 / CI Release Publish (RF-E10-2)

The goreleaser CI publish step (uploading artifacts to `releases.scpri.me/xns-cli/`)
is gated on RF-E10-2: the upload mechanism (SSH/HTTP-PUT/CI-var) must be confirmed
by DevOps before TP-12 can pass.

The `.goreleaser.yml` and `.gitlab-ci.yml` build stubs are in place; the upload
destination is a TODO placeholder until RF-E10-2 resolves.

## Branch A / ES-3 Billing-Card Deferred

`xns register` in v0.1.0 satisfies ES-3 **partially** (email-click only).
The billing-card verification step (E3 claim path integration) is deferred.
QA must not evaluate `xns register` against the billing-card standard.
