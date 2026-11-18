// Package security holds password hashing, signed tokens and random identifiers.
package security

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/argon2"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
)

// argon2id parameters, written into every hash as a PHC string. They match
// argon2-cffi's defaults, so hashes made by either implementation verify.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

// Each hash takes argonMemory; bounding how many run at once bounds what a
// burst of sign-ins can take.
var hashing = make(chan struct{}, 2)

func idKey(password, salt []byte, iterations, memory uint32, threads uint8, length uint32) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey(password, salt, iterations, memory, threads, length)
}

func HashPassword(password string) string {
	salt := RandomBytes(argonSaltLen)
	key := idKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime,
		argonThreads, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// VerifyPassword reports whether password matches hashed; a malformed or
// empty hash never matches.
func VerifyPassword(password, hashed string) bool {
	parts := strings.Split(hashed, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false
	}
	var memory, iterations uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &threads); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false
	}
	got := idKey([]byte(password), salt, iterations, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func RandomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// Token is n random bytes in URL-safe base64, for opaque single-use secrets.
func Token(n int) string {
	return base64.RawURLEncoding.EncodeToString(RandomBytes(n))
}

const idAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// ShortID is a random identifier that is a valid DNS label and Kubernetes name suffix.
func ShortID() string {
	const length = 10
	id := make([]byte, 0, length)
	for len(id) < length {
		for _, b := range RandomBytes(length) {
			// Rejection sampling keeps every character equally likely.
			if int(b) < 256-256%len(idAlphabet) && len(id) < length {
				id = append(id, idAlphabet[int(b)%len(idAlphabet)])
			}
		}
	}
	return string(id)
}

// Signer issues and checks HS256 tokens bound to an audience.
type Signer struct {
	key []byte
}

func NewSigner(secret string) *Signer {
	return &Signer{key: []byte(secret)}
}

func (s *Signer) Encode(audience, subject string, ttl time.Duration) string {
	now := time.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"aud": audience,
		"sub": subject,
		"iat": now.Unix(),
		"exp": now.Add(ttl).Unix(),
	})
	signed, err := token.SignedString(s.key)
	if err != nil {
		panic(err)
	}
	return signed
}

// Decode returns the subject of a valid, unexpired token for audience.
func (s *Signer) Decode(audience, token string) (string, error) {
	claims := jwt.RegisteredClaims{}
	_, err := jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) { return s.key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithAudience(audience),
		jwt.WithIssuedAt(),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return "", apierr.Unauthorized("invalid_token", "invalid or expired token")
	}
	return claims.Subject, nil
}
