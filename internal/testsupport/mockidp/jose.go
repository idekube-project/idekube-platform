package mockidp

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
)

// Algorithm is a JWS signature algorithm (RFC 7518) of issued ID tokens.
type Algorithm string

const (
	RS256 Algorithm = "RS256"
	ES256 Algorithm = "ES256"
)

const (
	rsaKeyBits      = 2048
	es256CoordBytes = 32
)

type signingKey struct {
	id        string
	algorithm Algorithm
	rsa       *rsa.PrivateKey
	ecdsa     *ecdsa.PrivateKey
}

func newSigningKey(algorithm Algorithm) (*signingKey, error) {
	key := &signingKey{id: rand.Text(), algorithm: algorithm}
	var err error
	switch algorithm {
	case RS256:
		key.rsa, err = rsa.GenerateKey(rand.Reader, rsaKeyBits)
	case ES256:
		key.ecdsa, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	default:
		return nil, fmt.Errorf("mockidp: unsupported signing algorithm %q", algorithm)
	}
	if err != nil {
		return nil, fmt.Errorf("mockidp: generate %s key: %w", algorithm, err)
	}
	return key, nil
}

// jwk is the public half of the key as an RFC 7517 JSON Web Key.
func (k *signingKey) jwk() (map[string]any, error) {
	key := map[string]any{"kid": k.id, "use": "sig", "alg": string(k.algorithm)}
	switch k.algorithm {
	case RS256:
		key["kty"] = "RSA"
		key["n"] = base64.RawURLEncoding.EncodeToString(k.rsa.N.Bytes())
		key["e"] = base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.rsa.E)).Bytes())
	case ES256:
		point, err := k.ecdsa.PublicKey.Bytes()
		if err != nil {
			return nil, fmt.Errorf("mockidp: encode ES256 public key: %w", err)
		}
		key["kty"] = "EC"
		key["crv"] = "P-256"
		key["x"] = base64.RawURLEncoding.EncodeToString(point[1 : 1+es256CoordBytes])
		key["y"] = base64.RawURLEncoding.EncodeToString(point[1+es256CoordBytes:])
	}
	return key, nil
}

// sign returns claims as a JWS in compact serialization (RFC 7515 §7.1).
func (k *signingKey) sign(claims map[string]any) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": string(k.algorithm), "kid": k.id, "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("mockidp: encode claims: %w", err)
	}
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(input))
	var signature []byte
	switch k.algorithm {
	case RS256:
		signature, err = rsa.SignPKCS1v15(rand.Reader, k.rsa, crypto.SHA256, digest[:])
	case ES256:
		var r, s *big.Int
		if r, s, err = ecdsa.Sign(rand.Reader, k.ecdsa, digest[:]); err == nil {
			// JWS carries R || S as fixed-size big-endian integers, not ASN.1 (RFC 7518 §3.4).
			signature = make([]byte, 2*es256CoordBytes)
			r.FillBytes(signature[:es256CoordBytes])
			s.FillBytes(signature[es256CoordBytes:])
		}
	}
	if err != nil {
		return "", fmt.Errorf("mockidp: sign with %s: %w", k.algorithm, err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}
