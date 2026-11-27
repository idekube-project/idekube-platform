# Security Policy

## Supported Versions

Security updates are provided for the latest minor release line:

| Version | Supported |
| ------- | --------- |
| 0.1.x   | Yes       |

## Reporting a Vulnerability

IDEKube Platform is a multi-tenant Kubernetes control plane. Please **do not** report security vulnerabilities through public GitHub issues, discussions, or pull requests.

Instead, report vulnerabilities confidentially using [GitHub Private Vulnerability Reporting](https://github.com/idekube-project/idekube-platform/security/advisories/new).

Please include as much of the following as possible:

- Affected component and version (e.g. `v0.1.0`, commit SHA, Helm chart version)
- Clear reproduction steps or a minimal proof of concept
- Potential security impact and any suggested mitigation

## Response Timeline

- **Acknowledgement**: Within 72 hours of submission
- **Triage & Assessment**: Within 7 days, including severity classification and an expected remediation plan
- **Fix & Disclosure**: We coordinate disclosure with the reporter and publish a patched release and GitHub Security Advisory once a fix is verified, crediting the reporter unless they prefer anonymity

## Scope

In scope:

- Control plane API server (`idekube`), worker agent (`idekube-agent`), workspace sidecar (`idekube-sidecar`), and CLI (`idkctl`)
- Envoy gateway configuration and workspace authorization
- Web console (`frontend/`)
- Official Helm charts (`deploy/helm/`) and Dockerfiles (`deploy/docker/`)

Out of scope:

- Vulnerabilities inside third-party workspace container images unless caused by platform configuration
- Vulnerabilities resulting from insecure operator configuration (e.g. running without TLS, disabling `NetworkPolicy`, or using development credentials in production)
