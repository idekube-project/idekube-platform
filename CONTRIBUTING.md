# Contributing to IDEKube Platform

Thank you for your interest in contributing to IDEKube Platform.

## Getting Started

1. Read [AGENTS.md](AGENTS.md) for the repository layout, architecture invariants, and coding conventions.
2. Follow [docs/docs/development/setup.md](docs/docs/development/setup.md) to set up a local development environment.
3. Install the commit message hook so commit subjects match CI checks:

```shell
make hooks
```

## Development Workflow

```shell
make dev.up            # Start local PostgreSQL and Valkey
make backend.run       # Run the API server on :8080
make frontend.run      # Run the web UI on :5173
make gen               # Regenerate protobuf, sqlc, OpenAPI, and TS clients
make fmt lint test     # Format, lint, and run standard tests
make lint.chart        # Lint and verify Helm charts
```

If you change `proto/`, SQL migrations or queries, API types, or routes, run `make gen` and commit the generated files. CI runs `make gen.check` and fails if generated code is stale.

## Pull Requests

- Keep pull requests focused on one logical change; avoid mixing refactors with behavior changes.
- Write all code, comments, commit messages, and documentation in English.
- Use [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `refactor:`, `docs:`, `build:`, `ci:`, `test:`, `chore:`) in lower case and imperative mood, with a subject line under 100 characters.
- Update the relevant pages in `docs/` whenever you change user-visible behavior, APIs, settings, permissions, or Helm values.
- Ensure `make gen.check`, `make lint`, and relevant tests pass before requesting review.

## Code of Conduct

Participation in this project is governed by our [Code of Conduct](CODE_OF_CONDUCT.md).

## Licensing and DCO

IDEKube Platform is licensed under the [Apache License, Version 2.0](LICENSE).

By submitting a contribution, you certify that you have the right to submit the work under the Apache-2.0 license (per the [Developer Certificate of Origin](https://developercertificate.org/)) and agree that your contribution will be licensed under the Apache-2.0 license.
