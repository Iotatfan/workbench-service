package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/iotatfan/workbench-service/internal/config"
)

type GitHubIdentity struct{ ID, Login string }
type IdentityProvider interface {
	AuthorizationURL(state, verifier string) string
	Exchange(context.Context, string, string) (GitHubIdentity, error)
}

// GitHubProvider never returns provider tokens or provider response bodies.
type GitHubProvider struct {
	config config.GitHubConfig
	client *http.Client
}

func NewGitHubProvider(cfg config.GitHubConfig) *GitHubProvider {
	return &GitHubProvider{config: cfg, client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (p *GitHubProvider) AuthorizationURL(state, verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id": {p.config.ClientID}, "redirect_uri": {p.config.CallbackURL}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"scope": {""}, "allow_signup": {"false"},
	}
	return "https://github.com/login/oauth/authorize?" + query.Encode()
}

func (p *GitHubProvider) Exchange(ctx context.Context, code, verifier string) (GitHubIdentity, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	form := url.Values{"client_id": {p.config.ClientID}, "client_secret": {p.config.ClientSecret}, "redirect_uri": {p.config.CallbackURL}, "code": {code}, "code_verifier": {verifier}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://github.com/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return GitHubIdentity{}, ErrProvider
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var token struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		Error       string `json:"error"`
	}
	if err := p.request(req, &token); err != nil {
		return GitHubIdentity{}, err
	}
	if token.Error != "" || token.AccessToken == "" || !strings.EqualFold(token.TokenType, "bearer") {
		return GitHubIdentity{}, ErrProvider
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
	if err != nil {
		return GitHubIdentity{}, ErrProvider
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	var user struct {
		ID    json.Number `json:"id"`
		Login string      `json:"login"`
		Type  string      `json:"type"`
	}
	if err := p.request(req, &user); err != nil {
		return GitHubIdentity{}, err
	}
	if !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(user.ID.String()) || user.Login == "" || user.Type != "User" {
		return GitHubIdentity{}, ErrProvider
	}
	return GitHubIdentity{ID: user.ID.String(), Login: user.Login}, nil
}

func (p *GitHubProvider) request(req *http.Request, dest any) error {
	req.Header.Set("User-Agent", "hobby-collection-workbench")
	response, err := p.client.Do(req)
	if err != nil {
		return ErrProvider
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ErrProvider
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 64*1024+1))
	if err != nil || len(body) > 64*1024 {
		return ErrProvider
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return ErrProvider
	}
	return nil
}
