package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
)

type memoryStore struct {
	mu       sync.Mutex
	states   map[string]OAuthState
	sessions map[string]Session
	err      error
}

func newMemoryStore() *memoryStore {
	return &memoryStore{states: map[string]OAuthState{}, sessions: map[string]Session{}}
}
func (s *memoryStore) PutState(_ context.Context, key string, state OAuthState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.states[key] = state
	return nil
}
func (s *memoryStore) ConsumeState(_ context.Context, key, binding string) (OAuthState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return OAuthState{}, s.err
	}
	state, ok := s.states[key]
	if !ok || !state.ExpiresAt.After(time.Now()) || subtle.ConstantTimeCompare([]byte(state.BindingHash), []byte(binding)) != 1 {
		return OAuthState{}, ErrNotFound
	}
	delete(s.states, key)
	return state, nil
}
func (s *memoryStore) PutSession(_ context.Context, key string, session Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.sessions[key] = session
	return nil
}
func (s *memoryStore) LoadSession(_ context.Context, key string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return Session{}, s.err
	}
	session, ok := s.sessions[key]
	if !ok || !session.ExpiresAt.After(time.Now()) {
		return Session{}, ErrNotFound
	}
	return session, nil
}
func (s *memoryStore) DeleteSession(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	delete(s.sessions, key)
	return nil
}

type fakeContributors struct {
	principal contributors.Principal
	err       error
	lastID    string
}

func (r *fakeContributors) FindActive(_ context.Context, id string) (contributors.Principal, error) {
	r.lastID = id
	return r.principal, r.err
}

type fakeProvider struct {
	err       error
	exchanges int
	verifier  string
}

func (p *fakeProvider) AuthorizationURL(state, verifier string) string {
	p.verifier = verifier
	return "https://github.com/login/oauth/authorize?state=" + state
}
func (p *fakeProvider) Exchange(_ context.Context, code, verifier string) (GitHubIdentity, error) {
	p.exchanges++
	if code != "github-code" || verifier != p.verifier {
		return GitHubIdentity{}, ErrProvider
	}
	return GitHubIdentity{ID: "9007199254740993", Login: "VERIFIED-login"}, p.err
}

func authEngine(h *Handler) *gin.Engine {
	g := gin.New()
	g.Use(func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() })
	g.GET("/begin", h.Enabled(), h.Begin)
	g.GET("/callback", h.Enabled(), h.Callback)
	g.GET("/session", h.Enabled(), h.RequireSession(), h.Session)
	g.POST("/create", h.Enabled(), h.RequireSession(), h.CSRF(), func(c *gin.Context) { c.Status(204) })
	g.POST("/logout", h.Enabled(), h.RequireSession(), h.CSRF(), h.Logout)
	return g
}
func setupAuth() (*Handler, *memoryStore, *fakeContributors, *fakeProvider) {
	store := newMemoryStore()
	repository := &fakeContributors{principal: contributors.Principal{ID: "contributor-id", GitHubUserID: "9007199254740993", GitHubLogin: "verified-login"}}
	provider := &fakeProvider{}
	return NewHandler(provider, store, repository, "https://workbench.example.com", true), store, repository, provider
}
func cookieNamed(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}
func beginLogin(t *testing.T, g *gin.Engine) (string, *http.Cookie) {
	t.Helper()
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/begin", nil))
	if w.Code != 302 {
		t.Fatalf("begin: %d %s", w.Code, w.Body)
	}
	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	binding := cookieNamed(w, stateCookie)
	if binding == nil {
		t.Fatal("missing browser binding")
	}
	return location.Query().Get("state"), binding
}

func TestLoginSessionCSRFRotationLogout(t *testing.T) {
	h, store, repository, _ := setupAuth()
	g := authEngine(h)
	state, binding := beginLogin(t, g)
	if !binding.HttpOnly || !binding.Secure || binding.Path != "/" || binding.Domain != "" || binding.SameSite != http.SameSiteLaxMode || binding.MaxAge != 600 {
		t.Fatalf("unsafe state cookie: %+v", binding)
	}
	callback := httptest.NewRequest("GET", "/callback?state="+state+"&code=github-code&return_to=https://evil.example", nil)
	callback.AddCookie(binding)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, callback)
	if w.Code != 303 || w.Header().Get("Location") != "https://workbench.example.com/auth/callback" || repository.lastID != "9007199254740993" {
		t.Fatalf("callback: %d %v", w.Code, w.Header())
	}
	sessionCookie := cookieNamed(w, SessionCookie)
	if sessionCookie == nil || !sessionCookie.Secure || !sessionCookie.HttpOnly || sessionCookie.Domain != "" || sessionCookie.Path != "/" || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.MaxAge != 28800 {
		t.Fatalf("unsafe session cookie: %+v", sessionCookie)
	}
	getSession := httptest.NewRequest("GET", "/session", nil)
	getSession.AddCookie(sessionCookie)
	w = httptest.NewRecorder()
	g.ServeHTTP(w, getSession)
	var session struct {
		User      contributors.Principal `json:"user"`
		CSRFToken string                 `json:"csrfToken"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || session.User.ID != "contributor-id" || session.User.GitHubUserID != "9007199254740993" || session.CSRFToken == "" || strings.Contains(w.Body.String(), sessionCookie.Value) {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		name, origin, csrf string
		status             int
	}{
		{"missing", "", "", 403}, {"wrong origin", "https://evil.example", session.CSRFToken, 403}, {"wrong csrf", h.frontendOrigin, "wrong", 403}, {"valid", h.frontendOrigin, session.CSRFToken, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/create", nil)
			req.AddCookie(sessionCookie)
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("X-CSRF-Token", tc.csrf)
			w := httptest.NewRecorder()
			g.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
	// A second successful login invalidates the prior session token.
	state, binding = beginLogin(t, g)
	req := httptest.NewRequest("GET", "/callback?state="+state+"&code=github-code", nil)
	req.AddCookie(binding)
	req.AddCookie(sessionCookie)
	w = httptest.NewRecorder()
	g.ServeHTTP(w, req)
	newCookie := cookieNamed(w, SessionCookie)
	if newCookie == nil || newCookie.Value == sessionCookie.Value {
		t.Fatal("session token was not rotated")
	}
	if _, exists := store.sessions[sessionCookie.Value]; exists {
		t.Fatal("old session still valid")
	}
	csrf := store.sessions[newCookie.Value].CSRFToken
	req = httptest.NewRequest("POST", "/logout", nil)
	req.AddCookie(newCookie)
	req.Header.Set("Origin", h.frontendOrigin)
	req.Header.Set("X-CSRF-Token", csrf)
	w = httptest.NewRecorder()
	g.ServeHTTP(w, req)
	cleared := cookieNamed(w, SessionCookie)
	if w.Code != 204 || len(store.sessions) != 0 || cleared == nil || cleared.MaxAge != -1 {
		t.Fatalf("logout: %d %s", w.Code, w.Body)
	}
}

func TestCallbackFailuresAndReplay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		change    func(*memoryStore, *fakeContributors, *fakeProvider, *http.Request, string)
		status    int
		marker    string
		exchanges int
	}{
		{"wrong binding", func(_ *memoryStore, _ *fakeContributors, _ *fakeProvider, r *http.Request, _ string) {
			r.Header.Del("Cookie")
		}, 400, "invalid_oauth_state", 0},
		{"expired", func(s *memoryStore, _ *fakeContributors, _ *fakeProvider, _ *http.Request, state string) {
			record := s.states[state]
			record.ExpiresAt = time.Now().Add(-time.Minute)
			s.states[state] = record
		}, 400, "invalid_oauth_state", 0},
		{"unapproved", func(_ *memoryStore, r *fakeContributors, _ *fakeProvider, _ *http.Request, _ string) {
			r.err = contributors.ErrNotApproved
		}, 303, "contributor_not_whitelisted", 1},
		{"renamed account", func(_ *memoryStore, r *fakeContributors, _ *fakeProvider, _ *http.Request, _ string) {
			r.principal.GitHubLogin = "previous-login"
		}, 303, "contributor_not_whitelisted", 1},
		{"database offline", func(_ *memoryStore, r *fakeContributors, _ *fakeProvider, _ *http.Request, _ string) {
			r.err = errors.New("offline")
		}, 303, "service_unavailable", 1},
		{"redis offline", func(s *memoryStore, _ *fakeContributors, _ *fakeProvider, _ *http.Request, _ string) {
			s.err = errors.New("offline")
		}, 303, "service_unavailable", 0},
		{"provider offline", func(_ *memoryStore, _ *fakeContributors, p *fakeProvider, _ *http.Request, _ string) {
			p.err = ErrProvider
		}, 303, "oauth_failed", 1},
		{"provider denied", func(_ *memoryStore, _ *fakeContributors, _ *fakeProvider, r *http.Request, _ string) {
			r.URL.RawQuery += "&error=access_denied"
		}, 303, "oauth_failed", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, store, repository, provider := setupAuth()
			g := authEngine(h)
			state, binding := beginLogin(t, g)
			req := httptest.NewRequest("GET", "/callback?state="+state+"&code=github-code", nil)
			req.AddCookie(binding)
			tc.change(store, repository, provider, req, state)
			w := httptest.NewRecorder()
			g.ServeHTTP(w, req)
			if w.Code != tc.status || !strings.Contains(w.Body.String()+w.Header().Get("Location"), tc.marker) || len(store.sessions) != 0 || provider.exchanges != tc.exchanges {
				t.Fatalf("%d %s %v", w.Code, w.Body, w.Header())
			}
		})
	}
	h, _, _, provider := setupAuth()
	g := authEngine(h)
	state, binding := beginLogin(t, g)
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("GET", "/callback?state="+state+"&code=github-code", nil)
		req.AddCookie(binding)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if i == 0 && w.Code != 303 || i == 1 && w.Code != 400 {
			t.Fatalf("replay %d: %d", i, w.Code)
		}
	}
	if provider.exchanges != 1 {
		t.Fatal("replay reached GitHub")
	}
}

func TestSessionFailuresAndDisabledLogin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Handler, *memoryStore, *fakeContributors, string)
		status int
		code   string
	}{
		{"expired", func(_ *Handler, s *memoryStore, _ *fakeContributors, token string) {
			record := s.sessions[token]
			record.ExpiresAt = time.Now().Add(-time.Minute)
			s.sessions[token] = record
		}, 401, "authentication_required"},
		{"revoked", func(_ *Handler, _ *memoryStore, r *fakeContributors, _ string) { r.err = contributors.ErrNotApproved }, 403, "contributor_not_whitelisted"},
		{"approved login changed", func(_ *Handler, _ *memoryStore, r *fakeContributors, _ string) { r.principal.GitHubLogin = "other" }, 403, "contributor_not_whitelisted"},
		{"legacy session", func(_ *Handler, s *memoryStore, _ *fakeContributors, token string) {
			record := s.sessions[token]
			record.GitHubLogin = ""
			s.sessions[token] = record
		}, 403, "contributor_not_whitelisted"},
		{"identity mismatch", func(_ *Handler, _ *memoryStore, r *fakeContributors, _ string) { r.principal.ID = "different" }, 403, "contributor_not_whitelisted"},
		{"database offline", func(_ *Handler, _ *memoryStore, r *fakeContributors, _ string) { r.err = errors.New("offline") }, 503, "service_unavailable"},
		{"redis offline", func(_ *Handler, s *memoryStore, _ *fakeContributors, _ string) { s.err = errors.New("offline") }, 503, "service_unavailable"},
		{"disabled", func(h *Handler, _ *memoryStore, _ *fakeContributors, _ string) { h.enabled = false }, 503, "service_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, store, repository, _ := setupAuth()
			token, err := secret()
			if err != nil {
				t.Fatal(err)
			}
			store.sessions[token] = Session{ContributorID: "contributor-id", GitHubUserID: "9007199254740993", GitHubLogin: "verified-login", CSRFToken: "csrf", ExpiresAt: time.Now().Add(time.Hour)}
			tc.change(h, store, repository, token)
			req := httptest.NewRequest("GET", "/session", nil)
			req.AddCookie(&http.Cookie{Name: SessionCookie, Value: token})
			w := httptest.NewRecorder()
			authEngine(h).ServeHTTP(w, req)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if tc.status == 403 {
				if _, exists := store.sessions[token]; exists {
					t.Fatal("revoked session retained")
				}
			}
		})
	}
}
