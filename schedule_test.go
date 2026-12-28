package main

import (
	"testing"
	"time"
)

func TestIgnoreSchedule(t *testing.T) {
	zone := time.FixedZone("KST", 9*3600)
	for _, tc := range []struct {
		start, end string
		h, m       int
		active     bool
		until      int
	}{
		{"00:55", "01:10", 0, 54, false, 1},
		{"00:55", "01:10", 0, 55, true, 15},
		{"00:55", "01:10", 1, 10, false, 1425},
		{"23:55", "00:10", 23, 58, true, 12},
		{"23:55", "00:10", 0, 0, true, 10},
		{"23:55", "00:10", 0, 10, false, 1425},
	} {
		s := Schedule{true, tc.start, tc.end}
		now := time.Date(2026, 12, 29, tc.h, tc.m, 15, 0, zone)
		if s.validate() != nil || s.active(now) != tc.active || s.boundary(now).Sub(now) != time.Duration(tc.until)*time.Minute-15*time.Second {
			t.Fatal(tc, s.boundary(now))
		}
	}
	if defaults.active(time.Now()) || !defaults.boundary(time.Now()).IsZero() {
		t.Fatal("default must be disabled")
	}
	for _, bad := range []string{"00:55", "24:00", "1:00", "", "01:60"} {
		c := defaults
		c.Schedule = Schedule{true, "00:55", bad}
		if c.validate() == nil {
			t.Fatal(bad)
		}
	}
}
