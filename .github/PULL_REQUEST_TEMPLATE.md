## Summary

<!-- Explain what this change does and why. -->

Fixes #

## Type of Change

- [ ] Bug fix
- [ ] New feature
- [ ] Refactor / maintenance
- [ ] Documentation
- [ ] Helm chart / CI / build

## Checklist

- [ ] Commit subjects follow [Conventional Commits](CONTRIBUTING.md#pull-requests)
- [ ] `make gen.check` passes (generated files committed if sources changed)
- [ ] `make fmt lint test` (or relevant subsystem tests) passes
- [ ] `make lint.chart` passes (if `deploy/helm/` changed)
- [ ] Documentation updated in `docs/` (if user-visible behavior, API, settings, permissions, or Helm values changed)
- [ ] Schema migrations are expand-only and rolling-upgrade safe (if migrations changed)
