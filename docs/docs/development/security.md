---
title: Security guardrails
---

These are release requirements, not aspirations. Every change must name the security boundaries it touches and preserve them in code, tests and documentation.

## Threat model

Treat workspace code and images as hostile. Treat members as unable to cross team or role boundaries. Expect anonymous floods, malicious authenticated callers, compromised external services and a compromised worker. Expect replicas to die between statements, workers to disconnect after completing work, caches and read replicas to lag, object storage to hold damaged data, and CLI or browser clients to receive hostile resource names and URLs.

A release stops for a credible path to cross-tenant access, persistent access after revocation, remote or client-side code execution, crashes, data loss, silent corruption, unsealed secrets at rest, or a default installation that fails open. Do not release an open P0/P1 finding, verified or reasoned; prove or refute it first.

## Identity, tenancy and secrets

- Register operations with `api.Register` and the narrowest access declaration. A platform permission never replaces `team.Authorize` on the resource's current team.
- Lock in one order (`team`, plugin rows, `workspace`, `volume` or `template`), then authorize and validate state on the locked rows—across creation, cloning, transfer, member removal, revisions and deletion. Never hold database locks across external network calls.
- Make revocation authoritative across every channel. Bind access tokens, workspace tokens, step-up confirmations and impersonation sessions to `credentials_version` and active parent sessions; logout, session wipe, password reset, disablement or demotion must end child tokens, confirmations and gateway sessions without letting a stale cache or read replica authorize a write or mint a new credential.
- Mark account-owner-only changes `api.Personal`, including persistent webhooks, preferences and anything that survives impersonation. Narrow API-token scopes on every internal subrequest.
- Seal every stored secret with `Signer.Seal`, including runtime `settings.Secret` values exported in backups, and audit sensitive exports and backup downloads. Bind masked secret round-trips to their configured target origin so repointing an endpoint cannot exfiltrate an existing secret. During resealing, compare and swap the ciphertext read so concurrent rotations or revocations are never overwritten.
- Keep secrets and single-use tickets out of URLs, upstream requests, logs, audit details, job payloads, metric labels and error text.

## Gateways, input and outbound connections

- Strip platform and workspace session cookies (`idekube_ws`, `idekube_session`) and internal headers on every upstream gateway route, including public and SSH-tunneled paths where access checks are bypassed. Exchange entry tickets via redirect without forwarding them upstream or caching single-use tickets.
- Trust `X-Forwarded-For` only from explicitly configured proxy CIDRs or hop counts, never all private address space by default.
- Enforce body bytes, header bytes, response-decoder caps, read deadlines and concurrency at the outer HTTP boundary across Huma routes, `api.HandleFunc`, MCP, WebSockets and sidecars. Bound decompression, directory walks, archive entries and every link queue, urgent lanes included; a peer that cannot drain a bounded queue loses the link, not memory.
- Enforce an outbound destination policy in `Dialer.Control` on every connection, redirect hop, JWKS fetch and sidecar call; never forward credentials cross-origin, and gate private LMS destinations behind an explicit administrator setting.
- Validate identifiers, hostnames and `http(s)` same-origin URLs before passing server or shared-team data to shells, `ProxyCommand`, `~/.ssh/config`, form actions or OS openers.
- Confine filesystem operations to `os.OpenRoot` (`O_NOFOLLOW | O_NONBLOCK`, regular files only where expected), restore restrictive directory modes after copying children, fail visibly on mid-stream read errors, and use atomic no-replace publication for `overwrite=false`.
- Validate archive and backup manifests (positive counts, full table sets, exact consumed bytes and stream `EOF`) before truncating tables, marking restores complete or deleting source archives.

## Reconciliation and isolation

- Make external work idempotent and level-triggered. Retain completed clone and transfer jobs until their outcome is recorded on the authoritative resource; never let a job TTL erase the only evidence of success.
- Make destructive, quota, ownership and gateway-admission decisions from primary state, never a lagging read replica or stale cache; never trust an informer cache alone to prove a singleton workload is absent before creating its replacement.
- Scope worker status, orphan pruning and recovery counters to that worker's `idekube.io/worker` label and bounded ranges so one compromised or co-located worker cannot delete another worker's PVCs or overflow global recovery state.
- Fence database restores with a durable marker independent of periodic epoch ticks, and ensure documented recovery jobs are permitted by default network policies.
- Keep workspace service-account tokens off, network policies fail closed (never omit `from:` on port rules), isolation transitions free of unprotected intervals, and `clone_only` credentials inside the sidecar boundary unavailable to workspace processes.

## Adversarial verification and release

Add a regression test for every boundary touched: post-lock revocation and cross-team transfer races; cross-replica revocation with delayed invalidation; public/SSH gateway cookie stripping; slow/oversized raw requests and redirected or DNS-rebinding outbounds; hostile workspace files, FIFOs, concurrent no-overwrite uploads and provisioning-credential isolation; delayed job observation, reseal CAS races, database restore fences and orphan pruning.

Pin CI actions to reviewed commit SHAs, verify that release and `backend/` Go-module tags resolve to the release commit, and publish checksums, SBOMs and signed provenance for binaries, images and charts. Keep open findings and reproductions in the Git-ignored `FIXME.md`, never in public docs, issues or pull requests.
