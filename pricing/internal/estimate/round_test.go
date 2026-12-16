package estimate

import "testing"

func TestRound2(t *testing.T) {
	for _, tc := range []struct{ in, want float64 }{
		{0, 0},
		{1.234, 1.23},
		{1.236, 1.24},
		{-1.234, -1.23},
		{-1.236, -1.24},
		{-0.006, -0.01},
		{-10, -10},
		{-1000.55, -1000.55},
	} {
		if got := round2(tc.in); got != tc.want {
			t.Errorf("round2(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
