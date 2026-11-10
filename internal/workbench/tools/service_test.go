package tools

import (
	"strings"
	"testing"
)

func TestValidateInput(t *testing.T) {
	valid := Input{Name: " Tool ", Description: " description ", Category: " Developer ", URL: " https://OWNER.github.io "}
	for _, tc := range []struct {
		name   string
		change func(*Input)
		valid  bool
	}{
		{"trim", func(*Input) {}, true},
		{"unicode name boundary", func(in *Input) { in.Name = strings.Repeat("界", 100) }, true},
		{"unicode name too long", func(in *Input) { in.Name = strings.Repeat("界", 101) }, false},
		{"missing name", func(in *Input) { in.Name = " " }, false},
		{"description boundary", func(in *Input) { in.Description = strings.Repeat("界", 1000) }, true},
		{"description too long", func(in *Input) { in.Description = strings.Repeat("界", 1001) }, false},
		{"category boundary", func(in *Input) { in.Category = strings.Repeat("界", 50) }, true},
		{"category too long", func(in *Input) { in.Category = strings.Repeat("界", 51) }, false},
		{"missing category", func(in *Input) { in.Category = "" }, false},
		{"missing url", func(in *Input) { in.URL = "" }, false},
		{"url too long", func(in *Input) { in.URL = "https://owner.github.io/" + strings.Repeat("a", 2048) }, false},
		{"nul", func(in *Input) { in.Name = "a\x00b" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := valid
			tc.change(&in)
			got, host, err := ValidateInput(in)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
			if tc.valid && (got.URL != "https://owner.github.io/" || host != "owner.github.io" || got.Description != strings.TrimSpace(in.Description)) {
				t.Fatalf("unexpected normalized input: %+v", got)
			}
		})
	}
}
