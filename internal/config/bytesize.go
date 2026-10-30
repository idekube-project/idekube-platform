package config

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// ByteSize is a number of bytes written as an integer with a binary unit, such as 100MiB.
type ByteSize int64

type byteUnit struct {
	suffix     string
	multiplier int64
}

// Largest unit first, so formatting picks the largest exact unit and parsing matches "MiB" before "B".
func byteUnits() []byteUnit {
	return []byteUnit{
		{"TiB", 1 << 40},
		{"GiB", 1 << 30},
		{"MiB", 1 << 20},
		{"KiB", 1 << 10},
		{"B", 1},
	}
}

var errNotByteSize = errors.New("is not a byte size")

func parseByteSize(text string) (ByteSize, error) {
	for _, unit := range byteUnits() {
		digits, ok := strings.CutSuffix(text, unit.suffix)
		if !ok {
			continue
		}
		if digits == "" || strings.TrimLeft(digits, "0123456789") != "" {
			return 0, errNotByteSize
		}
		n, err := strconv.ParseInt(digits, 10, 64)
		if err != nil || n > math.MaxInt64/unit.multiplier {
			return 0, errNotByteSize
		}
		return ByteSize(n * unit.multiplier), nil
	}
	return 0, errNotByteSize
}

func (s ByteSize) String() string {
	for _, unit := range byteUnits() {
		if s != 0 && int64(s)%unit.multiplier == 0 {
			return strconv.FormatInt(int64(s)/unit.multiplier, 10) + unit.suffix
		}
	}
	return strconv.FormatInt(int64(s), 10) + "B"
}

func (s *ByteSize) UnmarshalText(text []byte) error {
	parsed, err := parseByteSize(string(text))
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}
