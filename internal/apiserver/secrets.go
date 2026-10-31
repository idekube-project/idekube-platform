package apiserver

import (
	"crypto/sha256"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
)

// containsSecret reports whether a message of this type can carry an (idekube.secret) field, at any depth.
func containsSecret(message protoreflect.MessageDescriptor) bool {
	return containsSecretVisit(message, map[protoreflect.FullName]bool{})
}

func containsSecretVisit(message protoreflect.MessageDescriptor, visited map[protoreflect.FullName]bool) bool {
	if visited[message.FullName()] {
		return false
	}
	visited[message.FullName()] = true
	fields := message.Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		if apiannotations.IsSecret(field) {
			return true
		}
		if field.IsMap() {
			field = field.MapValue()
		}
		if field.Message() != nil && containsSecretVisit(field.Message(), visited) {
			return true
		}
	}
	return false
}

// clearSecrets clears every (idekube.secret) field of m, at any depth.
func clearSecrets(m protoreflect.Message) {
	m.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case apiannotations.IsSecret(field):
			m.Clear(field)
		case field.IsMap():
			if field.MapValue().Message() != nil {
				value.Map().Range(func(_ protoreflect.MapKey, entry protoreflect.Value) bool {
					clearSecrets(entry.Message())
					return true
				})
			}
		case field.IsList():
			if field.Message() != nil {
				list := value.List()
				for i := range list.Len() {
					clearSecrets(list.Get(i).Message())
				}
			}
		case field.Message() != nil:
			clearSecrets(value.Message())
		}
		return true
	})
}

// requestHash fingerprints a request for Idempotency-Key reuse detection. Secret fields are left out so that the
// stored fingerprint cannot be used to guess a low-entropy secret such as a password.
func requestHash(req proto.Message) ([]byte, error) {
	redacted := proto.Clone(req)
	clearSecrets(redacted.ProtoReflect())
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(redacted)
	if err != nil {
		return nil, fmt.Errorf("apiserver: encode request for idempotency: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return sum[:], nil
}
