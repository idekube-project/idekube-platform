// Package security holds password hashing, signed tokens and random identifiers.
package security

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/argon2"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
)

// Argon2 is what hashing a password costs. Every hash records its own, so
// that hashes of another cost still verify.
type Argon2 struct {
	Time      uint32
	MemoryKiB uint32
	Threads   uint8
}

// DefaultArgon2 matches argon2-cffi's defaults, so hashes made by either
// implementation verify.
var DefaultArgon2 = Argon2{Time: 3, MemoryKiB: 64 * 1024, Threads: 4}

const (
	argonKeyLen  = 32
	argonSaltLen = 16
)

// Passwords hashes and verifies passwords as argon2id PHC strings.
type Passwords struct {
	cost Argon2
	// Each hash takes cost.MemoryKiB; bounding how many run at once bounds
	// what a burst of sign-ins can take.
	slots chan struct{}
}

func NewPasswords(cost Argon2) *Passwords {
	return &Passwords{cost: cost, slots: make(chan struct{}, 2)}
}

// idKey waits for a slot, or for ctx: a client that went away stops waiting.
func (p *Passwords) idKey(ctx context.Context, password, salt []byte, cost Argon2, length uint32) ([]byte, error) {
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-p.slots }()
	return argon2.IDKey(password, salt, cost.Time, cost.MemoryKiB, cost.Threads, length), nil
}

func (p *Passwords) Hash(ctx context.Context, password string) (string, error) {
	salt := RandomBytes(argonSaltLen)
	key, err := p.idKey(ctx, []byte(password), salt, p.cost, argonKeyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.cost.MemoryKiB, p.cost.Time,
		p.cost.Threads, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify reports whether password matches hashed; a malformed or empty hash
// never matches.
func (p *Passwords) Verify(ctx context.Context, password, hashed string) (bool, error) {
	cost, salt, want, ok := parsePHC(hashed)
	if !ok {
		return false, nil
	}
	got, err := p.idKey(ctx, []byte(password), salt, cost, uint32(len(want)))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1, err
}

// parsePHC reads an argon2id PHC string; ok is false for anything else.
func parsePHC(hashed string) (cost Argon2, salt, key []byte, ok bool) {
	parts := strings.Split(hashed, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return cost, nil, nil, false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &cost.MemoryKiB, &cost.Time, &cost.Threads); err != nil {
		return cost, nil, nil, false
	}
	salt, errSalt := base64.RawStdEncoding.DecodeString(parts[4])
	key, errKey := base64.RawStdEncoding.DecodeString(parts[5])
	return cost, salt, key, errSalt == nil && errKey == nil && len(key) > 0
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

// Digest is how secrets that are looked up, e.g. API tokens, are stored.
func Digest(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// Signer issues and checks HS256 tokens bound to an audience, and seals
// small secrets that must be read back, e.g. TOTP seeds. It signs and seals
// with its current key, and still checks and opens what earlier keys did,
// so that a leaked key can be replaced without signing everyone out or
// losing what was sealed.
type Signer struct {
	keys []key
}

type key struct {
	// Names the key in tokens and sealed values; derived from the secret.
	id     string
	secret []byte
	aead   cipher.AEAD
}

// NewSigner takes the current secret, then those it replaced.
func NewSigner(current string, previous ...string) *Signer {
	// Offline assembly (OpenAPI) may have no configured secret. Never use a blank key.
	if strings.TrimSpace(current) == "" {
		current = Token(32)
	}
	s := &Signer{}
	for _, secret := range append([]string{current}, previous...) {
		if strings.TrimSpace(secret) == "" {
			continue
		}
		sealing := sha256.Sum256([]byte("idekube seal\x00" + secret))
		block, err := aes.NewCipher(sealing[:])
		if err != nil {
			panic(err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			panic(err)
		}
		id := sha256.Sum256([]byte("idekube key\x00" + secret))
		s.keys = append(s.keys, key{id: string(id[:sealedID]), secret: []byte(secret), aead: aead})
	}
	return s
}

func (s *Signer) current() key { return s.keys[0] }

func (s *Signer) byID(id string) (key, bool) {
	for _, k := range s.keys {
		if k.id == id {
			return k, true
		}
	}
	return key{}, false
}

// Derive is a value only the current key yields for input, e.g. a pseudonym.
func (s *Signer) Derive(purpose, input string) string {
	mac := hmac.New(sha256.New, s.current().secret)
	mac.Write([]byte(purpose + "\x00" + input))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// A sealed value is the version, the key's id, a nonce and the ciphertext.
const (
	sealedVersion = 1
	sealedID      = 4
)

// Seal encrypts and authenticates plaintext with the current key.
func (s *Signer) Seal(plaintext []byte) []byte {
	k := s.current()
	out := append([]byte{sealedVersion}, k.id...)
	nonce := RandomBytes(k.aead.NonceSize())
	return k.aead.Seal(append(out, nonce...), nonce, plaintext, nil)
}

// Open reverses Seal, with whichever key sealed; it fails on anything Seal
// did not produce. A value sealed before keys had ids opens with any key.
func (s *Signer) Open(sealed []byte) ([]byte, error) {
	plain, _, err := s.openWith(sealed)
	return plain, err
}

// Stale reports whether sealed is a valid ciphertext that was encrypted with a
// previous key (or in the legacy unversioned format) rather than the current key.
func (s *Signer) Stale(sealed []byte) bool {
	if len(sealed) == 0 {
		return false
	}
	_, current, err := s.openWith(sealed)
	return err == nil && !current
}

// Reseal re-encrypts sealed under the current key when it is stale. When sealed
// is empty or already encrypted with the current key, it returns (sealed, false, nil).
func (s *Signer) Reseal(sealed []byte) ([]byte, bool, error) {
	if len(sealed) == 0 {
		return sealed, false, nil
	}
	plain, current, err := s.openWith(sealed)
	if err != nil {
		return nil, false, err
	}
	if current {
		return sealed, false, nil
	}
	return s.Seal(plain), true, nil
}

func (s *Signer) openWith(sealed []byte) (plain []byte, current bool, err error) {
	if len(sealed) > 1+sealedID && sealed[0] == sealedVersion {
		id := string(sealed[1 : 1+sealedID])
		for i, k := range s.keys {
			if k.id == id {
				if plain, err := open(k, sealed[1+sealedID:]); err == nil {
					return plain, i == 0, nil
				}
			}
		}
	}
	for _, k := range s.keys {
		if plain, err := open(k, sealed); err == nil {
			return plain, false, nil
		}
	}
	return nil, false, errors.New("no key opens the sealed value")
}

func open(k key, sealed []byte) ([]byte, error) {
	size := k.aead.NonceSize()
	if len(sealed) < size {
		return nil, errors.New("sealed value too short")
	}
	return k.aead.Open(nil, sealed[:size], sealed[size:], nil)
}

// Claims are what a token says beyond its audience.
type Claims struct {
	Subject string
	// The sign-in session the token belongs to, if any.
	Session string
	// When it expires, read from a token; Encode takes a lifetime instead.
	Expires time.Time
	// Who acts as the subject, if someone does: RFC 8693's act claim.
	Actor *Actor
	// Subject's credentials_version when issued; nil for pre-upgrade tokens.
	CredentialsVersion *int64
}

// Actor is someone acting as a token's subject, until a time.
type Actor struct {
	Subject            string `json:"sub"`
	Username           string `json:"name"`
	Until              int64  `json:"until"`
	Session            string `json:"sid,omitempty"`
	CredentialsVersion *int64 `json:"ver,omitempty"`
}

type claims struct {
	jwt.RegisteredClaims
	Session            string `json:"sid,omitempty"`
	Actor              *Actor `json:"act,omitempty"`
	CredentialsVersion *int64 `json:"ver,omitempty"`
}

func (s *Signer) Encode(audience, subject string, ttl time.Duration) string {
	return s.EncodeClaims(audience, Claims{Subject: subject}, ttl)
}

func (s *Signer) EncodeClaims(audience string, c Claims, ttl time.Duration) string {
	now := time.Now()
	var ver *int64
	if c.CredentialsVersion != nil {
		v := *c.CredentialsVersion
		ver = &v
	}
	var actor *Actor
	if c.Actor != nil {
		a := *c.Actor
		if a.CredentialsVersion != nil {
			v := *a.CredentialsVersion
			a.CredentialsVersion = &v
		}
		actor = &a
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Audience: jwt.ClaimStrings{audience}, Subject: c.Subject,
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
		Session: c.Session, Actor: actor, CredentialsVersion: ver,
	})
	k := s.current()
	token.Header["kid"] = hex.EncodeToString([]byte(k.id))
	signed, err := token.SignedString(k.secret)
	if err != nil {
		panic(err)
	}
	return signed
}

// Decode returns the subject of a valid, unexpired token for audience.
func (s *Signer) Decode(audience, token string) (string, error) {
	c, err := s.DecodeClaims(audience, token)
	return c.Subject, err
}

func (s *Signer) DecodeClaims(audience, token string) (Claims, error) {
	parsed := claims{}
	_, err := jwt.ParseWithClaims(token, &parsed, func(t *jwt.Token) (any, error) {
		// A token from before keys had ids was signed with the current key.
		kid, _ := t.Header["kid"].(string)
		if kid == "" {
			return s.current().secret, nil
		}
		id, err := hex.DecodeString(kid)
		if k, ok := s.byID(string(id)); ok && err == nil {
			return k.secret, nil
		}
		return nil, errors.New("signed with an unknown key")
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithAudience(audience),
		jwt.WithIssuedAt(),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return Claims{}, apierr.Unauthorized("invalid_token", "invalid or expired token")
	}
	return Claims{
		Subject:            parsed.Subject,
		Session:            parsed.Session,
		Expires:            parsed.ExpiresAt.Time,
		Actor:              parsed.Actor,
		CredentialsVersion: parsed.CredentialsVersion,
	}, nil
}
