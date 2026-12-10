package sources

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestCanonicalURL(t *testing.T) {
	body, err := os.ReadFile("testdata/url_rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct{ Name, Input, Canonical, Host string }
	if err := json.Unmarshal(body, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range fixtures {
		t.Run(fixture.Name, func(t *testing.T) {
			canonical, host, err := CanonicalURL(fixture.Input)
			if fixture.Canonical == "" {
				if err == nil {
					t.Fatalf("accepted invalid URL: %q", canonical)
				}
				return
			}
			if err != nil || canonical != fixture.Canonical || host != fixture.Host {
				t.Fatalf("got (%q, %q, %v), want (%q, %q)", canonical, host, err, fixture.Canonical, fixture.Host)
			}
			again, _, err := CanonicalURL(canonical)
			if err != nil || again != canonical {
				t.Fatalf("not idempotent: %q, %v", again, err)
			}
		})
	}
}

func TestCanonicalURLDNSLengthLimits(t *testing.T) {
	label := strings.Repeat("a", 63)
	maxHost := strings.Join([]string{label, label, label, strings.Repeat("b", 61)}, ".")
	for _, tc := range []struct {
		name, host string
		valid      bool
	}{
		{name: "maximum label and hostname", host: maxHost, valid: true},
		{name: "hostname too long", host: maxHost + "b"},
		{name: "label too long", host: label + "a.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, host, err := CanonicalURL("https://" + tc.host + "/")
			if tc.valid && (err != nil || host != tc.host) {
				t.Fatalf("expected valid hostname, got %q and %v", host, err)
			}
			if !tc.valid && err == nil {
				t.Fatal("accepted hostname above length limit")
			}
		})
	}
}
