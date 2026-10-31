package crypto

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestSealedFormatRoundTrip(t *testing.T) {
	nonce := bytes.Repeat([]byte{7}, nonceSize)
	ciphertext := bytes.Repeat([]byte{9}, tagSize+5)
	for _, kekVersion := range []string{"1", "projects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/3", strings.Repeat("v", math.MaxUint16)} {
		header, err := encodeHeader(kekVersion, []byte("wrapped"), nonce, len(ciphertext))
		if err != nil {
			t.Fatalf("encodeHeader() error = %v", err)
		}
		value, err := parseSealed(append(header, ciphertext...))
		if err != nil {
			t.Fatalf("parseSealed() error = %v", err)
		}
		if value.kekVersion != kekVersion || string(value.wrappedDEK) != "wrapped" || !bytes.Equal(value.nonce, nonce) ||
			!bytes.Equal(value.ciphertext, ciphertext) || !bytes.Equal(value.header, header) {
			t.Fatalf("parseSealed() did not return the encoded fields for KEK version of %d bytes", len(kekVersion))
		}
	}
}

func TestEncodeHeaderRejectsFieldsOutsideTheFormat(t *testing.T) {
	nonce := make([]byte, nonceSize)
	for name, test := range map[string]struct {
		kekVersion string
		wrapped    []byte
	}{
		"empty KEK version":     {"", []byte("w")},
		"oversized KEK version": {strings.Repeat("v", math.MaxUint16+1), []byte("w")},
		"empty wrapped key":     {"1", nil},
		"oversized wrapped key": {"1", make([]byte, math.MaxUint16+1)},
	} {
		if _, err := encodeHeader(test.kekVersion, test.wrapped, nonce, 0); err == nil {
			t.Fatalf("%s: encodeHeader() accepted it", name)
		}
	}
}

func TestParseSealedRejectsZeroLengthFields(t *testing.T) {
	for name, sealed := range map[string][]byte{
		"zero KEK version length":     append([]byte{formatVersion1, 0, 0}, make([]byte, 64)...),
		"zero wrapped key length":     append([]byte{formatVersion1, 0, 1, 'v', 0, 0}, make([]byte, 64)...),
		"KEK version past the end":    {formatVersion1, 0xff, 0xff, 'v'},
		"missing wrapped key length":  {formatVersion1, 0, 1, 'v'},
		"ciphertext shorter than tag": append([]byte{formatVersion1, 0, 1, 'v', 0, 1, 'w'}, make([]byte, nonceSize+tagSize-1)...),
	} {
		if _, err := parseSealed(sealed); !errors.Is(err, ErrMalformed) {
			t.Fatalf("%s: parseSealed() error = %v, want ErrMalformed", name, err)
		}
	}
}
