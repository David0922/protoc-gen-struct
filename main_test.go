package main

import "testing"

// TestExtractLanguage verifies parsing bare, key-value, and empty plugin language parameters
//
// t: test harness
func TestExtractLanguage(t *testing.T) {
	tests := []struct{ param, expected string }{
		{"go", "go"},
		{"lang=go", "go"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := extractLanguage(tt.param); got != tt.expected {
			t.Errorf("extractLanguage(%q) = %q, want %q", tt.param, got, tt.expected)
		}
	}
}
