package main

import (
	"slices"
	"testing"
)

// INV-OBS-007, AC-NFR-SEC-002 (proto lint): no (idekube.secret) field is reachable from a message declared in
// events.proto or listed as persisted (the audit event), through nested, map, oneof, and cyclic message fields.
// Secret fields outside persisted messages (requests, plugin calls) stay allowed.
func TestSecretContainmentRule(t *testing.T) {
	const reaches = "; keep (idekube.secret) fields out of persisted messages and read the secret from its owner's encrypted store"
	got, notes := checkLines(fixtureFiles(t, "credential", "events"),
		"idekube.fixture.v1.Audit",
		"idekube.fixture.v1.Leaky",
		"idekube.fixture.v1.CredentialKind",
		"idekube.fixture.v1.Missing",
		"idekube.absent.v1.Thing",
	)
	assertLines(t, "findings", got, []string{
		"idekube/fixture/v1/credential.proto: [secret-containment] idekube.fixture.v1.CredentialKind is listed in -persisted-messages but is not a message",
		"idekube/fixture/v1/credential.proto: [secret-containment] persisted message idekube.fixture.v1.Audit (listed in -persisted-messages) reaches secret field idekube.fixture.v1.Credential.token via Audit.wrapper.credential.token" + reaches,
		"idekube/fixture/v1/credential.proto: [secret-containment] persisted message idekube.fixture.v1.Missing is listed in -persisted-messages but package idekube.fixture.v1 does not define it; update the list",
		"idekube/fixture/v1/events.proto: [secret-containment] persisted message idekube.fixture.v1.Choice (declared in events.proto) reaches secret field idekube.fixture.v1.Credential.token via Choice.credential.token" + reaches,
		"idekube/fixture/v1/events.proto: [secret-containment] persisted message idekube.fixture.v1.Direct (declared in events.proto) reaches secret field idekube.fixture.v1.Direct.api_key via Direct.api_key" + reaches,
		"idekube/fixture/v1/events.proto: [secret-containment] persisted message idekube.fixture.v1.Mapped (declared in events.proto) reaches secret field idekube.fixture.v1.Credential.token via Mapped.credentials.value.token" + reaches,
		"idekube/fixture/v1/events.proto: [secret-containment] persisted message idekube.fixture.v1.Outer.Inner (declared in events.proto) reaches secret field idekube.fixture.v1.Outer.Inner.key via Inner.key" + reaches,
		"idekube/fixture/v1/events.proto:13:3: [secret-containment] persisted message idekube.fixture.v1.Leaky (declared in events.proto) reaches secret field idekube.fixture.v1.Credential.token via Leaky.wrapper.credential.token" + reaches,
	})
	if want := []string{"persisted message idekube.absent.v1.Thing is not checked yet: no file declares its package"}; !slices.Equal(notes, want) {
		t.Errorf("notes = %q, want %q", notes, want)
	}
}

func TestSecretContainmentIgnoresSecretsOutsidePersistedMessages(t *testing.T) {
	got, notes := checkLines(fixtureFiles(t, "credential"))
	assertLines(t, "findings", got, nil)
	if len(notes) != 0 {
		t.Errorf("notes = %q, want none", notes)
	}
}
