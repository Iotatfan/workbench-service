package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/iotatfan/workbench-service/internal/config"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGitHubProvider(t *testing.T) {
	p := NewGitHubProvider(config.GitHubConfig{ClientID: "client", ClientSecret: "secret", CallbackURL: "https://api.example.com/api/workbench/v1/auth/github/callback"})
	authorize, err := url.Parse(p.AuthorizationURL("state", "verifier"))
	if err != nil {
		t.Fatal(err)
	}
	q := authorize.Query()
	if q.Get("scope") != "" || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || q.Get("redirect_uri") != p.config.CallbackURL {
		t.Fatal(q)
	}
	calls := 0
	p.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		body := ""
		if r.URL.Host == "github.com" {
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("client_secret") != "secret" || r.Form.Get("code_verifier") != "verifier" || r.Form.Get("code") != "code" || r.Header.Get("Accept") != "application/json" {
				t.Fatal("invalid token exchange")
			}
			body = `{"access_token":"provider-secret","token_type":"bearer"}`
		} else {
			if r.URL.String() != "https://api.github.com/user" || r.Header.Get("Authorization") != "Bearer provider-secret" {
				t.Fatal("invalid identity request")
			}
			body = `{"id":9007199254740993,"login":"renamed-user","type":"User"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	identity, err := p.Exchange(context.Background(), "code", "verifier")
	if err != nil || calls != 2 || identity.ID != "9007199254740993" || identity.Login != "renamed-user" {
		t.Fatalf("%+v %v", identity, err)
	}
	for _, body := range []string{`{"error":"secret token"}`, strings.Repeat("x", 65537), `malformed`} {
		p.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if _, err := p.Exchange(context.Background(), "code", "verifier"); !errors.Is(err, ErrProvider) || strings.Contains(err.Error(), "secret token") {
			t.Fatal("provider response leaked")
		}
	}
}
