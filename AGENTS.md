# AGENTS.md

IDEKube Platform — An open-source, Kubernetes-first cloud development environment (CDE) platform for enterprises and teams.

Stack: Go 1.27 + protobuf/Connect + PostgreSQL 14+ + Vue 3 (Node 24) + Kubernetes/Helm · package prefix: `idekube` · Env namespace: `IDEKUBE_*` · Author/namespace: `idekube-project`.
Pins: Go 1.27 · Node 24 · package_manager pnpm · UI vue · registry ghcr · Ubuntu 24.04

A repo-local `AGENTS.md`/`CLAUDE.md` overrides this file. When the repo already declares a rule, follow the repo; the defaults below apply when the repo is silent.

## Non-negotiables

- **The command index is Make.** Add a Make target instead of a one-off shell script.
- **Ask before adding dependencies.** No new runtime or dev dependency without explicit approval. Every dependency must be license-compatible with the project's OSI license (C-001); core code takes no cloud-vendor SDK (NFR-PORT-001).
- **Never commit** secrets, `.env`, closed-source vendor binaries, logs, build products, or media.
- **Never hand-edit generated code** (`internal/gen/`, the TS API client, OpenAPI); change the `.proto` and regenerate.
- **Fail fast.** Never swallow an error or `recover()` around a logic bug; return wrapped errors and fail hard on a state that would corrupt or silently falsify a result. Handle only genuinely non-fatal failures (best-effort telemetry) and log them narrowly. Bounded retries with idempotency keys on external calls are designed behavior (AP-7), not shims.
- **Sparse comments — only non-obvious "why".** Never narrate what the code does. Do not add comments unless asked.
- **No source code file over 600 lines.** Split as you approach it. Do not add responsibilities to an oversized file without first extracting cohesive helpers. Do not split an existing module/file without consent.
- **Config is the contract.** Prefer extending the config model over adding CLI flags. No hardcoded paths, magic numbers, or duplicated constants — put them in the config, registry, or schema.
- **No AI attribution.** Never add `Co-Authored-By:` or "Generated with" trailers for AI tools.
- **English** for code, comments, and commit messages; `docs/prd/` is written in Chinese with identifiers in English. Do not hard-wrap prose in Markdown or code. Do not cite documents or chapter numbers in code comments; requirement and decision IDs belong in task cards and PRs. Tests are the exception: they reference the `INV-*`/`AC-*` IDs they cover.
- **`docs/prd/` is the hand-written design baseline**, not generated output; its edit rules are in Terminology. API reference docs are generated from `proto/`.

## Makefile & Entry Points

- The Makefile is the single command index. Put helper scripts under `scripts/` and call them from targets. `web/` keeps `package.json` scripts (`dev`, `build`, `test`, `typecheck`); Make targets call them.
- Mark every phony target with `.PHONY`. Declare `.DEFAULT_GOAL := build`.
- Prefix progress echoes with `===========>` on the target that does the work.
- The format target is `fmt`. Provide `setup`, `build`, `run`, `lint`, `test`, `clean`, image/publish targets, and a `help` target that greps `## comment` suffixes.
- Required targets: `make test` (fast gate), `make test-<sub>` per subsystem (runs alone, green in CI), `make dev-up` (full stack on kind/k3d in ≤ 10 min, G-009). Proto codegen (buf → Go, OpenAPI, TS client) and `buf lint` run through Make targets.
- Split the Makefile into includes under `scripts/makefile/` (`common.mk`, `golang.mk`, …); build artifacts go under `_output/`.
- Overridable pins from the project header use `?=`.
- Derive `VERSION` from `git describe --tags --always --dirty`.
- `clean` removes `_output/`; `clean-all` also removes accumulated caches.
- Pass overrides on the command line (`make build-pkg PKG=...`) rather than environment-only conventions.

## Dependencies, Config & Secrets

- Top-level layout: `cmd/`, `proto/`, `internal/`, `plugins/`, `pkg/plugin/sdk/` (public plugin SDK), `conformance/`, `web/`, `deploy/helm/`, `deploy/compose/`, `scripts/`, `docs/`. Ignored: `_output/`, `build/`, `.cache/`.
- `scripts/` is the only home for tracked scripts.
- **Tracked templates, ignored live config.** Commit `*.example.yaml` and `.env.example`; gitignore the real files.
- Config precedence (FR-ADM-001): flag > env > YAML file > in-code defaults. One typed model (Viper + mapstructure); unknown keys fail. The schema is published as JSON Schema and validated at startup and by `idekube-platform config validate`. Secret values use `${env:VAR}` / `${file:/path}` references.
- Runtime-mutable settings (IdPs, Clusters, WorkspaceClasses, policies) live in the database and are managed through the API. Config-file entries for them are merged at startup, and the database wins.
- **Env vars use the `IDEKUBE_` prefix** and are parsed through the config layer, never read ad hoc. Group keys by area (`IDEKUBE_DB_*`, `IDEKUBE_OIDC_*`, …).
- Spell it `config`: `FooConfig` types, `config` variables, `*Config` parameters. Never `cfg`/`Cfg`, except where a framework API dictates its own name.
- Control-plane secrets come from k8s Secrets or CI secrets. Never commit them. Never default a production secret to a usable value.
- Workspace secret env vars never land in k8s Secrets or the Pod spec: the Agent hands them to the Supervisor over local gRPC after `Register`. Plugin secrets are decrypted by the host and passed per call, never via env or files.
- Stored credentials are envelope-encrypted (KeyProvider KEK + per-record DEK); passwords are Argon2id hashes; third-party tokens are never persisted in plaintext (C-009).

## JavaScript / TypeScript

- TypeScript for all code in `web/`. Keep dependencies minimal and **injectable** for tests (pass the API client, `fetchFn`, factories) — tests must not hit live services.
- Type-check with `vue-tsc --noEmit` (script `typecheck`); run tests with vitest.
- Package manager is **pnpm**. Pin Node 24 in `package.json` `engines` and `.nvmrc`.
- Build with **Vite**; the UI library is Vue (see the Vue section).

## Go

- Module `github.com/idekube-project/idekube-platform`; pin `go 1.27` in `go.mod`. No `replace` directives pointing at local checkouts.
- APIs are protobuf, generated with **buf**, served with **connect-go** on `net/http`: public APIs speak Connect (gRPC, gRPC-Web, JSON); Agent, Gateway, and external plugins speak gRPC. No Gin, no hand-written REST handlers, no swagger comments. JSON fields are camelCase.
- CLI **Cobra**, config **Viper** (`mapstructure:"camelCase"`), SQL **pgx** (`LISTEN/NOTIFY` on a dedicated direct connection), migrations **golang-migrate** style embedded via `embed.FS`, logging **`log/slog`** (JSON); the gateway's per-request access log may use **zerolog** on its hot path when a benchmark shows the gain. The gateway is `net/http` + `httputil.ReverseProxy` + `gliderlabs/ssh` (ADR-0005).
- Layout: `cmd/<binary>/` is thin Cobra wiring (`idekube-platform server|controller|gateway|all-in-one|migrate|config|admin`, `idekube-agent`, `idekube-supervisor run|snapshot`, `idekube`). A command that needs the database, the KEK, or a binary's config file belongs to that binary; the `idekube` CLI only calls the public API. Domain logic lives in `internal/core/<module>/` (`iam`, `tenancy`, `workspace`, `runtime`, `gateway`, `storage`, `scm`, `observability`, `plugin`) plus `internal/core/db` and `internal/core/crypto`. Process assembly lives in `internal/{server,controller,gateway,agent,supervisor}/`; generated code in `internal/gen/`; concrete implementations in `plugins/<point>/<impl>/`.
- Dependency direction (INV-PLG-001, depguard in CI): `internal/core/**` never imports `plugins/**`; provider SDKs such as `k8s.io/client-go` appear only in their plugin. Modules call each other only through domain service interfaces and never touch another module's tables.
- Service interfaces live in the owning module. Modules form a layered DAG (ADR-0020): a lower module never imports an upper one; when it needs to call upward, it defines a narrow callback interface that it owns, the upper module implements it, and process assembly wires it in (or the call goes through an outbox event). Cross-cutting types and tables live in `internal/core/db` (spec in `docs/prd/04-subsystems/db/`): `Tx`, repository base, `TenantScope`, `Actor`, the transactional outbox and its commit-watermark cursor, `global_lease` and `shard_leases` with their write-back predicates, and idempotency keys. `var _ XxxService = (*Service)(nil)` compile-time checks; constructor injection. Connect handlers decode, authorize, and map errors; they contain no business logic.
- Hand-written SQL (no ORM) lives only in per-module repositories built on the shared repository base and `Tx` from `internal/core/db`. Every tenant-table query takes a `TenantScope` (`TeamScope`/`SubtreeScope`; `GlobalScope` only with a reason, which is audited); never bypass it (INV-TEN-008). CI rejects tenant-table SQL outside such a repository.
- `idekube-supervisor` is a static binary (`CGO_ENABLED=0`): it is injected into arbitrary user images (A-007).
- Tests: `go test ./...` plus `golangci-lint` (with depguard). Extension points `runtime` and `identity` must pass their `conformance/` suites.
- Inject version via ldflags (`GitVersion` / `GitCommit` / `GitTreeState` / `BuildDate`).

## Web Frontend (Vue)

Stack:

- Vue 3 + Vue Router + Vite + TypeScript in `web/`.
- Page-level views are single-file components. Prefer component-local state; add a store only when multiple routes share it.

API layer:

- The API client is **generated** from `proto/` by the codegen target, the same source as the Go server and OpenAPI. Never edit it; regenerate after a `.proto` change.
- One client instance centralizes auth and error handling. Branch on `ErrorDetail.reason` (e.g. `QUOTA_EXCEEDED`), never on message text.
- Live workspace state comes from the streaming/SSE subscription, not polling.

Auth & routing:

- The session is the server-issued cookie; never store tokens in `localStorage`. A router guard redirects unauthenticated users. Admin routes are gated by permission checks; UI gating is cosmetic, the server enforces authorization.
- Cookie-authenticated requests carry the custom anti-CSRF header the server requires (SameSite + custom header, NFR-SEC-009). Session cookies are host-only `__Host-` cookies on the console host (no `Domain` attribute), so they never reach workspace hosts; the console host must not overlap any workspace entry host (ADR-0021).

Environment & dev:

- Frontend env vars use the `IDEKUBE_` prefix (Vite `envPrefix`). Vite inlines them into the bundle, so `web/` always builds in an isolated environment that holds no backend secrets. The dev server proxies `/api` to the local backend; in production the `server` role of `idekube-platform` serves the built SPA from the same origin as `/api`.

## Concurrency

In-process:

- Guard every piece of shared mutable state with an explicit lock; make the owner and locking model evident in code.
- Do not share state across goroutines without a defined owner. If a resource assumes a single owning goroutine (e.g. an Agent stream), enforce that at the boundary.
- Producer/consumer channels and buffers are bounded; expose backlog and latency metrics. Telemetry may drop the oldest item; audit and outbox events are never dropped (at-least-once).
- Application-level singletons are initialized once before the server starts, never in `init()` or at package load; tests initialize them explicitly.

Across replicas (state lives in PostgreSQL, ADR-0004/0006):

- Every `desiredState` write to a Workspace — user API and system actions alike (inactivity, max running duration, suspension, archival, forced decommission) — goes through the workspace command entry with `generation` optimistic locking (`UPDATE … WHERE generation = :expected`, `409` on conflict); system writes are audited with actor `SYSTEM` and a reason. Creation inserts the initial `phase`; after that only reconcile writes `phase`, conditioned on the `generation` it read, the current `phase`, and the lease it holds (the Shard's `shard_leases` epoch, or, for a Workspace without a Shard or whose Shard is `DECOMMISSIONED`, holding an unexpired `global_lease`). Admin operations write desired state only and never set `phase` directly; no statement writes `desiredState` and `phase` together. System paths never rely on an idempotent command to change state; they use the explicit command (e.g. `CancelArchive` with a system `CancelReason`).
- A Shard is reconciled only by the single controller replica holding its `shard_leases` row; global jobs run under `global_lease`. Never coordinate replicas through in-memory state.
- A Cluster may have multiple Shards. Each Shard has a single active Agent (or a standby that can take over).
- Outbox consumers are durable cursors (single runner, `db.OutboxCursor.Next/Advance`), broadcast readers (per-replica position via `OutboxCursor.ReadFrom`, snapshot fallback), or wake-up only (NOTIFY); register every event→consumer pair in the db spec registry. Any incremental read of a DB table uses a `(txid, id)` position below the commit watermark (`db.WatermarkPredicate`), never a serial, an app-generated ID, or a timestamp. Work queues with per-row state claim rows with `FOR UPDATE SKIP LOCKED`.
- Revocation entries are written through iam's `RevocationWriter` in the same transaction as the authorization change, never by an outbox consumer.
- Platform DB connections set `idle_in_transaction_session_timeout`, `statement_timeout`, and `lock_timeout` from config `db.session.*`. Lock order: clusters → shards → workspaces → volumes → shard_leases; writebacks lock the workspace row first and evaluate the lease fence as the last statement.
- Planned Shard retirement goes drain → admin evacuation → decommission. It never relies on disconnecting an Agent; force-decommission is only for a Shard or Cluster that is truly lost.

## Terminology

- **One canonical term per concept.** The glossary is `docs/prd/README.md` §7; entity, state, and event names come from `docs/prd/02-domain/`. Never invent a synonym; if a concept has no term, ask.
- A name is globally unique and identical (modulo case convention) across proto field, Go symbol, DB column, config key, metric, and UI; never spell the same concept two ways.
- PRD identifiers (`FR-*`, `NFR-*`, `INV-*`, `SM-*`, `ADR-*`, `AC-*`, `FS-*`, `T-*`, `OQ-*`) are stable and never reused. State names and error reasons are `UPPER_SNAKE`; condition types and reasons are PascalCase (`InstanceLost`, `ProvisioningTimeout`).
- Do not rename an established term, a serialized field, a wire type, or a UI string casually; those are external contracts. If a rename is required, do it in one patch with the matching migrations.
- `docs/prd/` is authoritative. Read the relevant section before touching that surface. Implementation changes in `docs/prd/` are limited to syncing `04-subsystems/<sub>/interfaces.md` with an interface change in the same patch. Everything else there belongs to the `system-architect` agent; reviews go to `docs/prd/reviews/`. When code must contradict a doc, stop and report the conflict.
- Never change an architecture decision without an ADR. ADRs are append-only; a replaced one is marked `superseded by ADR-xxxx`.
- Prefer generic names for new abstractions unless an external contract requires a specific name. Proto fields, metric names, and UI labels are contracts — treat them like the glossary.

## Kubernetes & Deployment

- **No CRDs for platform state.** PostgreSQL is the only source of truth (C-005, ADR-0004); Kubernetes objects are derived runtime state built only inside `plugins/runtime/kubernetes`. The workspace domain model never mentions Pods, Namespaces, or other K8s concepts (C-004).
- The control plane never calls cluster APIs or holds kubeconfigs; `idekube-agent` dials out to it and owns all cluster interaction (AP-3, C-006).
- Target EKS/GKE/AKS/ACK, RKE2, k3s, and air-gapped clusters (C-003): no cloud-specific APIs; every external dependency sits behind an extension point.
- Template manifests with **helm** (`deploy/helm/*`); single-host installs use `deploy/compose/`. Keep values external; do not hardcode domains, issuers, or image tags in templates. Cover install, upgrade (migrations run on start unless disabled), and uninstall. Validate `helm template` before committing template changes.
- Ingress: specify the ingress class. TLS terminates at the `gateway` role or upstream; external access is HTTPS only. Never assume wildcard DNS or certificates — path routing is the fallback (C-007, ADR-0005).
- Configuration that must survive upgrades (PVC, identity, credentials) is not recreated by a helm upgrade; set `storageClassName` when the cluster requires it.
- **Pin the image tag** in values; images come from `ghcr.io/idekube-project/<image>`, one repository per binary (`idekube-platform`, `idekube-agent`, `idekube-supervisor`, …).
- The Kubernetes provider builds typed client-go objects, never YAML strings. Admin-authored templates render with `text/template` plus a template-function library, never string concatenation.

## Project Conventions

- **IDs are ULIDs.** Every entity `id` is a lowercase 26-char ULID string (time-ordered), never a UUID; gateway host/path routing and SSH usernames parse it.
- **Desired vs observed.** APIs and system actions write only `desiredState`, through the workspace command entry; controllers drive `phase` along the `SM-*` transitions in `02-domain/state-machines.md`. Every transitional state has a deadline (AP-2, AP-7, ADR-0006).
- **No direct server↔controller RPC.** They communicate through DB state, the transactional outbox, and `LISTEN/NOTIFY` (payload carries IDs only).
- **One RPC = one transaction.** The audit event goes into the outbox in the same transaction. Provider calls and other side effects never run inside a transaction; controllers run them asynchronously with `instanceId`/`volumeId` as idempotency keys. Write RPCs accept `Idempotency-Key` (24 h). Exception: batch RPCs and system commands that apply the same command to many workspaces (e.g. `ArchiveShardWorkspaces`) run one short transaction per workspace via `db.BatchRunner`; each sub-transaction writes its own audit event, the RPC may partially succeed and returns per-item results, and replays are idempotent under `Idempotency-Key + "/" + workspaceId`.
- **Authorization is declared, default-deny.** Every RPC carries exactly one authorization declaration, enforced by the middleware (ADR-0009, ADR-0017): exactly one `(idekube.authz).permission` for user principals, or a service-level `(idekube.authz).principal` (`GATEWAY`, `AGENT`, `AGENT_REGISTRATION`, `INSTANCE`) for service identities, scoped to the credential's `subjectRef` — never both, never neither. When fields or scopes need different permissions, split the RPC; handlers never choose a permission. Fixed domain rules declared in the PRD (grant ceilings, target rules, workspace access scope, second-resource and recipient checks) run in the owning domain service. Operations that need consent from two parties are split into Send/Receive RPCs. RPCs split by scope are named `<Verb><My|Team|Platform><Noun>`; acronyms keep one casing (`IDE`, `SSH`, `PAT`).
- **Proto is the single source of truth** for APIs and extension points: `proto/idekube/<module>/v1/`, plugins as `idekube.plugin.<point>.v1`; built-in and external plugins implement the same generated interface (ADR-0007). `buf lint` stays clean.
- **Plugin calls go through the plugin-framework wrapper** (INV-PLG-002): per-extension-point timeout, circuit breaker, metrics, and `traceparent`. Only idempotent read calls (`Describe`, `Health`, `Stat`, `ParseContextURL`) are retried; write calls are retried by the owning business logic with idempotency keys. Long-lived streams (`long_lived_stream = true`, e.g. `WatchInstances`, `AcquireLeadership`) use an idle/heartbeat timeout instead of a deadline, are neither retried nor counted by the circuit breaker, and are re-established by the caller; any `AcquireLeadership` error means `LOST` (ADR-0015). One failing plugin never blocks other extension points. Built-in plugins are registered explicitly in process assembly (`internal/{server,controller,gateway,agent}/`), never via `init()` or blank imports; the wrapper applies to built-in and external plugins alike.
- **Side effects without an idempotency key.** When the external system offers no idempotency key (e.g. SMTP), the owning logic writes a delivery record with a unique key before the call, retries a bounded number of times, and accepts rare duplicates. This exception covers only side effects that change no platform state, such as notifications.
- **Contract evolution (ADR-0008):** until the first tagged release, superseded fields, RPCs, and enum values are deleted outright, not deprecated. From the first tagged release on, fields are never removed — mark them `deprecated`; breaking changes go to a parallel `v2`. Errors are gRPC status + `ErrorDetail{reason, domain: "idekube"}`; lists page with `pageSize` + `pageToken`. Control plane vN accepts Agent vN-1, and Agent vN accepts Supervisor vN and vN-1 (the Supervisor never talks to the control plane), via protocol negotiation (NFR-OPS-005). DB migrations are versioned, idempotent, and N-1 compatible (FR-ADM-007, NFR-OPS-003).
- **Observability.** Metrics are `idekube_<subsystem>_<name>[_<unit>]`, where `<subsystem>` is a module name (including `db`) or `api` and `<unit>` is omitted only for unitless gauges, with high-cardinality labels (`team_id`, `workspace_id`) off by default. Logs are JSON with `component`, `request_id`, `trace_id`, and known entity IDs; `password`, `token`, `secret`, `authorization` keys and JWT-shaped values are redacted. `traceparent` propagates across Agent streams. No outbound telemetry by default (NFR-PORT-002).

## Git & Commits

- Use **Conventional Commits**: `type(scope): summary`. Types: `feat`, `fix`, `docs`, `refactor`, `build`, `test`, `ci`, `misc`.
- The common form is `{feat|fix|docs|misc|refactor}: {message}` — reach for `build`, `test`, or `ci` only when the change is genuinely about those.
- Do not use `add`, `chore`, or `wip` as a type.
- Add a scope in parentheses only when it clarifies the area.
- Imperative mood, lowercase summary, no trailing period on the subject.
- One logical change per commit. Do not batch unrelated edits.
- For nontrivial or risky changes, the body states:

  ```text
  <what and why>

  Constraint: <the limiting condition>
  Rejected: <alternative> | <why not>
  Confidence: <low|medium|high>
  Scope-risk: <narrow|moderate|wide>
  Directive: <what future work must respect>
  Tested: <exact commands run>
  Not-tested: <known gaps>
  ```

- Never add AI attribution trailers (`Co-Authored-By:`, "Generated with").
- Never commit build outputs (binaries, `_output/`, images), secrets, logs, or media.
- Codegen output (`internal/gen/`, the TS API client in `web/`, the OpenAPI snapshot) is committed in the same change as its `.proto`. A git pre-commit hook installed by `make setup` reruns codegen and fails when the committed output is stale; CI diffs the OpenAPI snapshot.
- Agents: do not commit or push unless explicitly asked. Never amend, force-push, or skip hooks.

## Build & Release

- Dockerfiles are **multi-stage** when there is a toolchain to throw away: a build stage, a slim runtime stage that copies only artifacts. A single stage is fine when the base image already is the runtime.
- Every image and binary ships for `linux/amd64` and `linux/arm64` via `docker buildx` (NFR-PORT-003).
- **`docker-bake.hcl`** is the source of truth for all images. A thin Makefile wraps `docker buildx bake`.
- Tag with `git describe --tags` (or the bake `VERSION`). A registry `latest` alias is optional. **Pin the image tag in Kubernetes / helm values** — do not deploy `latest` to a shared environment.
- Publish to **GHCR** as `ghcr.io/idekube-project/<image>`.
- Platform images use `ubuntu:24.04` as the base; pin every tool version installed into an image.
- Every image and chart must be installable from a private mirror with no runtime internet access (air-gapped, NFR-PORT-002).
- Inject the build version at build time (`--build-arg GIT_VERSION` -> ldflags), with a runtime `git describe --tags --always` fallback for local dev.
- Run as a non-root user where the platform allows it.
- Before committing, run the repo's codegen, build, and test targets in order.

## Working Agreements for Agents

If you are a coding agent, read first, act second:

- Read `AGENTS.md`, `docs/prd/README.md`, and the `Makefile` before touching anything. Use the repo's targets/scripts; do not invent parallel commands.
- For a subsystem task, read in order: its `FR-*` → the entities, state machines, and invariants in `02-domain/` → related ADRs → `04-subsystems/<sub>/spec.md` and `interfaces.md` → its `AC-*` in `05-verification/acceptance-criteria.md`.
- When the repo and this file disagree, follow the repo and note the deviation.
- When the intent behind a feature or migration request is ambiguous or unspecified, or the work depends on an open `OQ-*`, ask before implementing. Do not fill the gap with a guess.

Task cards (`06-execution/implementation-plan.md`):

- Every `T-<SUB>-nn` task starts with a task card (`Task`, `Inputs`, `Outputs`, `Acceptance`, `Verify`, `Invariants`) that goes into the PR. Fill missing items before writing code.
- Grade A: do it directly. Grade B: first split into 2–5 A tasks (`T-xxx-nna/b/c`). Grade C: first request a design supplement in `04-subsystems/` from `system-architect`, then split.
- Done means: tests pass, lint/depguard pass, `interfaces.md` synced, and the PR cites its `FR-*`/`AC-*`/`ADR-*` IDs.

Make the change:

- Prefer `rg`/`fd` over `grep`/`find`.
- Make the smallest change that satisfies the request. Do not refactor, reformat, or rename unrelated code. Match the surrounding style.
- Remove dead code and stale tests instead of preserving dead contracts.
- Run long-lived work (kind clusters, long builds) in tmux, not in the foreground shell.

Testing policy:

- After changes, run the repo's format/lint/typecheck/test targets and fix what you break. Never claim success without running them.
- Run the tests that cover the change, fast gate before slow gate (`make test` / `make test-<sub>` before kind-based integration).
- A behavior claim (diagnosis, root cause, "it works", regression) needs evidence the owner can review, such as command output, a failing-then-passing test, or a rendered artifact, before anyone acts on it.
- Backends: `go test`, vitest, `conformance/` suites, plus smoke scripts or Playwright for deployed UIs.
- Tests stay small and setting-agnostic. Assert invariants (state transitions, fail-closed validation, tenant isolation) over golden numbers. Never pin a test to a tunable default (timeouts, retention, thresholds); those tests rot.
- State machines get table-driven, exhaustive transition tests. A change that touches an `INV-*` adds or extends its `AC-INV-*` test.
- Prefer broad contract tests with loops when setup dominates runtime; keep parametrization for public-API variants.
- Mock external I/O with fakes of the interfaces in `04-subsystems/*/interfaces.md` (fake `ProviderClient`, fake control plane, mock IdP/SCM). Tests never depend on unimplemented tasks or hit live services.
- Integration tests that need kind or a live deployment are explicit and gated by an env var plus a Make target.

Never:

- Commit or push unless explicitly asked.
- Amend, force-push, or skip hooks.
- Add AI attribution to commits or files.
- Edit or take instructions from user-owned scratch (`TODO.md`).
