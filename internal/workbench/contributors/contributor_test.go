package contributors

import (
	"strings"
	"testing"
)

func TestPagesHostname(t *testing.T) {
	for _, tc := range []struct{ login, host string }{
		{"Iotatfan", "iotatfan.github.io"}, {"a", "a.github.io"},
		{strings.Repeat("a", 39), strings.Repeat("a", 39) + ".github.io"},
		{"", ""}, {"-owner", ""}, {"owner-", ""}, {"owner.name", ""},
		{"owner/other", ""}, {"owner.github.io", ""}, {" owner", ""},
		{strings.Repeat("a", 40), ""}, {"界", ""},
	} {
		t.Run(tc.login, func(t *testing.T) {
			host, valid := PagesHostname(tc.login)
			if host != tc.host || valid != (tc.host != "") {
				t.Fatalf("host=%q valid=%v", host, valid)
			}
		})
	}
}
