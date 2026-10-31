package main

import (
	"strings"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

const acquiredMessage = "acquired the global lease; starting the leader tasks"

func controllerSpec(t *testing.T, dsn, instance string, sets ...string) processSpec {
	return processSpec{
		component: bootstrap.ComponentController,
		instance:  instance,
		roles:     processRoles{controller: true},
		dsn:       dsn,
		keyFile:   writeKeyFile(t),
		sets:      sets,
	}
}

func leaseHolder(t *testing.T, dsn string) string {
	t.Helper()
	var holder *string
	queryRow(t, dsn, "SELECT (SELECT holder FROM leases WHERE name = 'global' AND expires_at > now())", nil, &holder)
	if holder == nil {
		return ""
	}
	return *holder
}

// One controller replica holds the global lease and runs the leader tasks, including the audit dispatcher; a second
// replica stays standby until the first shuts down, whose graceful shutdown releases the lease instead of letting it
// expire.
func TestControllerGlobalLeaseHandover(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	// A TTL far above the renew interval tells a release apart from an expiry.
	const ttl = 20 * time.Second
	sets := []string{"controller.globalLease.ttl=" + ttl.String()}
	first := startProcess(t, controllerSpec(t, dsn, "controller-a", sets...))
	first.waitReady()
	waitFor(t, "controller-a leads", first.assembly.controller.Leading)
	marker := first.recordMarker(t)
	first.waitStored(t, dsn, marker)

	second := startProcess(t, controllerSpec(t, dsn, "controller-b", sets...))
	second.waitReady()
	time.Sleep(10 * 100 * time.Millisecond)
	if second.assembly.controller.Leading() || second.logs.hasMessage(t, acquiredMessage) {
		t.Fatal("controller-b runs the leader tasks while controller-a holds the global lease")
	}
	if holder := leaseHolder(t, dsn); !strings.HasPrefix(holder, "controller-a/") {
		t.Fatalf("global lease holder = %q, want controller-a", holder)
	}

	first.stop()
	stopped := time.Now()
	if !first.logs.hasMessage(t, "released the global lease") {
		t.Fatal("controller-a did not release the global lease on shutdown")
	}
	waitFor(t, "controller-b leads", second.assembly.controller.Leading)
	if waited := time.Since(stopped); waited >= ttl/2 {
		t.Fatalf("controller-b led %s after controller-a stopped; a released lease is taken at the next renew interval", waited)
	}
	if holder := leaseHolder(t, dsn); !strings.HasPrefix(holder, "controller-b/") {
		t.Fatalf("global lease holder = %q, want controller-b", holder)
	}
	marker = second.recordMarker(t)
	second.waitStored(t, dsn, marker)

	second.stop()
	if holder := leaseHolder(t, dsn); holder != "" {
		t.Fatalf("global lease holder after the last shutdown = %q, want released", holder)
	}
}
