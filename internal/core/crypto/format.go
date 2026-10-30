package crypto

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Sealed value layout, format version 1 (all integers big-endian):
//
//	version     uint8  = 1
//	kekVersion  uint16 length + bytes (KEK version that wrapped the DEK)
//	wrappedDEK  uint16 length + bytes (DEK wrapped by the KeyProvider)
//	nonce       12 bytes
//	ciphertext  AES-256-GCM ciphertext with its 16-byte tag
//
// The GCM additional data is the header (version through nonce) followed by the caller's associated data,
// so neither the header nor the owner binding can be changed without failing authentication.
const (
	formatVersion1 = 1
	dataKeySize    = 32
	nonceSize      = 12
	tagSize        = 16
	lengthSize     = 2
)

type sealedValue struct {
	header     []byte
	kekVersion string
	wrappedDEK []byte
	nonce      []byte
	ciphertext []byte
}

func encodeHeader(kekVersion string, wrappedDEK, nonce []byte, extraCapacity int) ([]byte, error) {
	if err := checkField("KEK version", len(kekVersion)); err != nil {
		return nil, err
	}
	if err := checkField("wrapped data key", len(wrappedDEK)); err != nil {
		return nil, err
	}
	size := 1 + lengthSize + len(kekVersion) + lengthSize + len(wrappedDEK) + len(nonce)
	header := make([]byte, 0, size+extraCapacity)
	header = append(header, formatVersion1)
	header = binary.BigEndian.AppendUint16(header, uint16(len(kekVersion)))
	header = append(header, kekVersion...)
	header = binary.BigEndian.AppendUint16(header, uint16(len(wrappedDEK)))
	header = append(header, wrappedDEK...)
	return append(header, nonce...), nil
}

func checkField(name string, size int) error {
	if size == 0 || size > math.MaxUint16 {
		return fmt.Errorf("crypto: key provider returned a %s of %d bytes, want 1..%d", name, size, math.MaxUint16)
	}
	return nil
}

func parseSealed(sealed []byte) (sealedValue, error) {
	if len(sealed) == 0 {
		return sealedValue{}, fmt.Errorf("%w: empty", ErrMalformed)
	}
	if sealed[0] != formatVersion1 {
		return sealedValue{}, fmt.Errorf("%w: unsupported format version %d", ErrMalformed, sealed[0])
	}
	rest := sealed[1:]
	kekVersion, rest, err := readField(rest, "KEK version")
	if err != nil {
		return sealedValue{}, err
	}
	wrappedDEK, rest, err := readField(rest, "wrapped data key")
	if err != nil {
		return sealedValue{}, err
	}
	if len(rest) < nonceSize+tagSize {
		return sealedValue{}, fmt.Errorf("%w: truncated nonce or ciphertext", ErrMalformed)
	}
	headerSize := len(sealed) - len(rest) + nonceSize
	return sealedValue{
		header:     sealed[:headerSize:headerSize],
		kekVersion: string(kekVersion),
		wrappedDEK: wrappedDEK,
		nonce:      rest[:nonceSize:nonceSize],
		ciphertext: rest[nonceSize:],
	}, nil
}

func readField(data []byte, name string) (field, rest []byte, err error) {
	if len(data) < lengthSize {
		return nil, nil, fmt.Errorf("%w: truncated %s length", ErrMalformed, name)
	}
	size := int(binary.BigEndian.Uint16(data))
	data = data[lengthSize:]
	if size == 0 || len(data) < size {
		return nil, nil, fmt.Errorf("%w: invalid %s length %d", ErrMalformed, name, size)
	}
	return data[:size:size], data[size:], nil
}

func additionalData(header, associatedData []byte) []byte {
	data := make([]byte, 0, len(header)+len(associatedData))
	data = append(data, header...)
	return append(data, associatedData...)
}

// AssociatedData encodes the owner of a sealed value, for example table, column, and row ID.
// Every part is length-prefixed, so different part lists never encode alike.
func AssociatedData(parts ...string) []byte {
	size := 0
	for _, part := range parts {
		size += binary.MaxVarintLen64 + len(part)
	}
	data := make([]byte, 0, size)
	for _, part := range parts {
		data = binary.AppendUvarint(data, uint64(len(part)))
		data = append(data, part...)
	}
	return data
}
