// Package e2e holds the end-to-end tests that run against the kind cluster of make dev-up through
// internal/testsupport/devcluster. They skip unless IDEKUBE_E2E is 1: run them with make test-e2e against a running dev
// cluster, or with make e2e, which creates the cluster, runs them, and deletes it.
package e2e
