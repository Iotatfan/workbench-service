package tools

import (
	"slices"
	"testing"
)

func TestSourceApprovalKeys(t *testing.T) {
	for _, test := range []struct {
		name string
		host string
		want []string
	}{
		{"apex", "example.com", []string{"example.com"}},
		{"direct descendant", "tools.example.com", []string{"tools.example.com", "*.example.com"}},
		{"nested descendant", "v2.tools.example.com", []string{"v2.tools.example.com", "*.tools.example.com", "*.example.com"}},
		{"similar label", "tools.not-example.com", []string{"tools.not-example.com", "*.not-example.com"}},
		{"different suffix", "tools.example.com.other.net", []string{"tools.example.com.other.net", "*.example.com.other.net", "*.com.other.net", "*.other.net"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := sourceApprovalKeys(test.host); !slices.Equal(got, test.want) {
				t.Fatalf("keys = %q, want %q", got, test.want)
			}
		})
	}
}
