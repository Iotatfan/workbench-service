package sources

import (
	"encoding/json"
	"os"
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
