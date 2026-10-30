package config

import (
	"errors"
	"testing"
)

func TestParseByteSize(t *testing.T) {
	tests := []struct {
		text    string
		want    ByteSize
		invalid bool
	}{
		{text: "0B", want: 0},
		{text: "512B", want: 512},
		{text: "4KiB", want: 4 << 10},
		{text: "100MiB", want: 100 << 20},
		{text: "2GiB", want: 2 << 30},
		{text: "1TiB", want: 1 << 40},
		{text: "100MB", invalid: true},
		{text: "100", invalid: true},
		{text: "MiB", invalid: true},
		{text: "-1MiB", invalid: true},
		{text: "1.5GiB", invalid: true},
		{text: " 1GiB", invalid: true},
		{text: "100mib", invalid: true},
		{text: "9999999TiB", invalid: true},
	}
	for _, tt := range tests {
		got, err := parseByteSize(tt.text)
		if tt.invalid {
			if !errors.Is(err, errNotByteSize) {
				t.Errorf("parseByteSize(%q) error = %v, want errNotByteSize", tt.text, err)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("parseByteSize(%q) = %d, %v; want %d", tt.text, got, err, tt.want)
		}
	}
}

func TestByteSizeStringRoundTrips(t *testing.T) {
	for _, size := range []ByteSize{0, 1, 1023, 1 << 10, 3 << 20, 100 << 20, 2 << 30, 1<<30 + 1, 5 << 40} {
		parsed, err := parseByteSize(size.String())
		if err != nil || parsed != size {
			t.Errorf("parseByteSize(%q) = %d, %v; want %d", size.String(), parsed, err, size)
		}
	}
}
