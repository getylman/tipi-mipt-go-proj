package validate

import "testing"

func TestIsUUID(t *testing.T) {
	for in, want := range map[string]bool{
		"550e8400-e29b-41d4-a716-446655440000":   true,
		"550E8400-E29B-41D4-A716-446655440000":   true,
		"":                                       false,
		"user-1":                                 false,
		"550e8400e29b41d4a716446655440000":       false,
		"550e8400-e29b-41d4-a716-44665544000g":   false,
		"550e8400-e29b-41d4-a716-446655440000\n": false,
	} {
		if got := IsUUID(in); got != want {
			t.Errorf("IsUUID(%q) = %v, want %v", in, got, want)
		}
	}
}
