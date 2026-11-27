# Changelog

All notable changes to IDEKube Platform are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

> Note: During the `v0.x` release series, minor releases may introduce breaking changes to APIs, Helm values, or CLI flags, documented in each release's notes.

## [Unreleased]

## [0.1.0] - TBD

Initial public release of IDEKube Platform under the Apache-2.0 license.

### Added

- **Control plane (`idekube`)**: Replicated, level-triggered Go API server backed by PostgreSQL and Valkey, with runtime-editable settings, database migrations, backup/restore, audit logging, and Prometheus metrics.
- **Multi-cluster workers (`idekube-agent` & Envoy gateway)**: Outbound WebSocket worker link with snapshot reconciliation, Envoy xDS workspace routing and `ext_authz` access enforcement, mTLS workspace sidecar (`idekube-sidecar`), and multi-node gang-scheduled clusters.
- **Workspaces, storage & templates**: Self-service workspaces from curated, versioned templates; persistent volumes with sharing, resizing, cloning, and S3 archive/restore; workspace network isolation policies.
- **Access control, teams & billing**: Local accounts, OIDC / OAuth 2.0, TOTP and WebAuthn/passkeys, permission-based roles, scoped personal API tokens, teams, quotas, accelerator accounting, credit plans, and idle shutdown.
- **Built-in plugins**: Analysis, Branding, Canvas LMS LTI 1.3 integration, and Git forge integration.
- **Command-line client (`idkctl`)**: Cross-platform CLI for workspace management, SSH tunneling, port forwarding, file transfers, template authoring, administration, and local Model Context Protocol (MCP) server support.
- **Web console**: Vue 3 + TypeScript SPA with English, Chinese, and French localization and light/dark themes.
- **Helm charts (`idekube-platform` & `idekube-worker`)**: Production-ready Kubernetes deployment charts with Pod Security Standards hardening, least-privilege RBAC, NetworkPolicies, optional HPA/PDB, GitOps secret pinning, and air-gapped registry support.

[Unreleased]: https://github.com/idekube-project/idekube-platform/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/idekube-project/idekube-platform/releases/tag/v0.1.0
