# Changelog

All notable changes to IDEKube Platform are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

> Note: During the `v0.x` release series, minor releases may introduce breaking changes to APIs, Helm values, or CLI flags, documented in each release's notes.

## [Unreleased]

## [0.1.0] - 2026-12-01

Initial public release of IDEKube Platform under the Apache-2.0 license.

### Added

- **Control plane (`idekube`)**: Replicated, level-triggered Go API server backed by PostgreSQL and Valkey, with runtime-editable settings, database migrations, backup/restore, audit logging, opt-in API CORS, and Prometheus metrics.
- **Multi-cluster workers (`idekube-agent` & Envoy gateway)**: Outbound WebSocket worker link with snapshot reconciliation, Envoy xDS workspace routing and `ext_authz` access enforcement (including opt-in cross-origin iframe session cookies), mTLS workspace sidecar (`idekube-sidecar`) with live workspace-level SSH key push via API, opaque mixed-slice accelerator classes with shared physical capacity accounting, and multi-node gang-scheduled clusters.
- **Workspaces, storage & templates**: Self-service workspaces from curated, versioned templates with reviewed `root` shell tasks, atomic workspace edits with mounts, and atomic template save-and-submit; persistent volumes with sharing, per-workspace `sub_path` mounts, resizing, cloning, S3 archive/restore, and administrator adoption of external Kubernetes PVCs with read-only watch and snapshot recovery; workspace network isolation policies.
- **Access control, teams & billing**: Local accounts, OIDC / OAuth 2.0, TOTP and WebAuthn/passkeys, permission-based roles, scoped personal API tokens, teams, quotas, per-tier accelerator accounting and pricing, credit plans, and idle shutdown.
- **Built-in plugins**: Analysis, Branding, Canvas LMS LTI 1.3 integration, and Git forge integration.
- **Command-line client (`idkctl`)**: Cross-platform CLI for workspace management, SSH tunneling, port forwarding, file transfers, template authoring, administration, and local Model Context Protocol (MCP) server support.
- **Web console**: Vue 3 + TypeScript SPA with a visual template task editor, searchable paginated pickers for large tenants, English, Chinese, and French localization, and light/dark themes.
- **Helm charts (`idekube-platform` & `idekube-worker`)**: Production-ready Kubernetes deployment charts with Pod Security Standards hardening, least-privilege RBAC, NetworkPolicies, optional HPA/PDB, GitOps secret pinning, and air-gapped registry support.

[Unreleased]: https://github.com/idekube-project/idekube-platform/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/idekube-project/idekube-platform/releases/tag/v0.1.0
