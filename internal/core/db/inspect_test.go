package db

import (
	"testing"
	"time"
)

func TestSettingDuration(t *testing.T) {
	for _, tt := range []struct {
		value, unit string
		want        time.Duration
	}{
		{"0", "s", 0}, {"300", "s", 300 * time.Second}, {"250", "ms", 250 * time.Millisecond}, {"5", "min", 5 * time.Minute},
	} {
		if got, err := settingDuration(tt.value, tt.unit); err != nil || got != tt.want {
			t.Errorf("settingDuration(%q, %q) = %s, %v; want %s", tt.value, tt.unit, got, err, tt.want)
		}
	}
	for _, bad := range [][2]string{{"x", "s"}, {"1", "h"}, {"1", ""}} {
		if _, err := settingDuration(bad[0], bad[1]); err == nil {
			t.Errorf("settingDuration(%q, %q) accepted", bad[0], bad[1])
		}
	}
}
