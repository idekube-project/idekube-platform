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

## Coding Work

Rules for writing code, tests, builds, and deployment manifests live in `.agents/agents/coding-agent.md` (also reachable as `.claude/agents/coding-agent.md`): Makefile conventions, layout and config, Go, API/data conventions, concurrency, the web frontend, Kubernetes, build and release, task cards, and the testing policy.

- Delegate implementation work to the `coding-agent` subagent when the tool supports subagents.
- Any agent that writes, reviews, or plans code without delegating must read `.agents/agents/coding-agent.md` first and follow it.

## Terminology

- **One canonical term per concept.** The glossary is `docs/prd/README.md` §7; entity, state, and event names come from `docs/prd/02-domain/`. Never invent a synonym; if a concept has no term, ask.
- A name is globally unique and identical (modulo case convention) across proto field, Go symbol, DB column, config key, metric, and UI; never spell the same concept two ways.
- PRD identifiers (`FR-*`, `NFR-*`, `INV-*`, `SM-*`, `ADR-*`, `AC-*`, `FS-*`, `T-*`, `OQ-*`) are stable and never reused. State names and error reasons are `UPPER_SNAKE`; condition types and reasons are PascalCase (`InstanceLost`, `ProvisioningTimeout`).
- Do not rename an established term, a serialized field, a wire type, or a UI string casually; those are external contracts. If a rename is required, do it in one patch with the matching migrations.
- `docs/prd/` is authoritative. Read the relevant section before touching that surface. Implementation changes in `docs/prd/` are limited to syncing `04-subsystems/<sub>/interfaces.md` with an interface change in the same patch. Everything else there belongs to the `system-architect` agent; reviews go to `docs/prd/reviews/`. When code must contradict a doc, stop and report the conflict.
- Never change an architecture decision without an ADR. ADRs are append-only; a replaced one is marked `superseded by ADR-xxxx`.
- Prefer generic names for new abstractions unless an external contract requires a specific name. Proto fields, metric names, and UI labels are contracts — treat them like the glossary.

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

## Working Agreements for Agents

Read first, act second:

- Read `AGENTS.md`, `docs/prd/README.md`, and the `Makefile` before touching anything. Use the repo's targets/scripts; do not invent parallel commands.
- When the repo and this file disagree, follow the repo and note the deviation.
- When the intent behind a request is ambiguous or unspecified, or the work depends on an open `OQ-*`, ask before acting. Do not fill the gap with a guess.
- Make the smallest change that satisfies the request. Do not refactor, reformat, or rename unrelated content.
- A behavior claim (diagnosis, root cause, "it works", regression) needs evidence the owner can review before anyone acts on it.

Never:

- Commit or push unless explicitly asked.
- Amend, force-push, or skip hooks.
- Add AI attribution to commits or files.
- Edit or take instructions from user-owned scratch (`TODO.md`).
