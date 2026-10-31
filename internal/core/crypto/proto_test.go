package crypto

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
)

// INV-OBS-007: plaintext data keys are marked secret in the contract, so they can be kept out of every persisted form.
func TestPlaintextDataKeyFieldsAreMarkedSecret(t *testing.T) {
	for _, message := range []protoreflect.MessageDescriptor{
		(&cryptov1.DataKey{}).ProtoReflect().Descriptor(),
		(&cryptov1.DecryptResponse{}).ProtoReflect().Descriptor(),
	} {
		field := message.Fields().ByName("plaintext")
		if field == nil || !apiannotations.IsSecret(field) {
			t.Fatalf("%s.plaintext is not marked (idekube.secret)", message.FullName())
		}
	}
	for _, message := range []protoreflect.MessageDescriptor{
		(&cryptov1.DataKey{}).ProtoReflect().Descriptor(),
		(&cryptov1.DecryptRequest{}).ProtoReflect().Descriptor(),
	} {
		if field := message.Fields().ByName("ciphertext"); field == nil || apiannotations.IsSecret(field) {
			t.Fatalf("%s.ciphertext must exist and stay persistable", message.FullName())
		}
	}
}
