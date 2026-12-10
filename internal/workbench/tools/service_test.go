package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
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

func TestCreatePagesAndExternalHostPolicy(t *testing.T) {
	principal := contributors.Principal{ID: "local-id", GitHubUserID: "42", GitHubLogin: "Iotatfan"}
	for _, tc := range []struct {
		name, url     string
		repositoryErr error
		want          error
		calls         int
	}{
		{"own project", "https://iotatfan.github.io/project/", nil, nil, 1},
		{"case and default port", "https://IOTATFAN.github.io:443/a/../tool/", nil, nil, 1},
		{"different user", "https://other.github.io/tool/", nil, ErrSourceNotWhitelisted, 0},
		{"organization", "https://endfield-org.github.io/tool/", nil, ErrSourceNotWhitelisted, 0},
		{"prefix spoof", "https://iotatfan-evil.github.io/", nil, ErrSourceNotWhitelisted, 0},
		{"suffix spoof", "https://iotatfan.github.io.evil.example/", ErrSourceNotWhitelisted, ErrSourceNotWhitelisted, 1},
		{"approved custom domain", "https://workbench.iotatfan.com/", nil, nil, 1},
		{"unapproved custom domain", "https://workbench.iotatfan.com/", ErrSourceNotWhitelisted, ErrSourceNotWhitelisted, 1},
		{"nested Pages subdomain", "https://x.iotatfan.github.io/", nil, ErrInvalidInput, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository := &fakeRepository{err: tc.repositoryErr}
			_, err := NewService(repository).Create(context.Background(), principal, Input{Name: "Tool", Category: "Dev", URL: tc.url})
			if !errors.Is(err, tc.want) || repository.calls != tc.calls {
				t.Fatalf("err=%v calls=%d", err, repository.calls)
			}
		})
	}
}
