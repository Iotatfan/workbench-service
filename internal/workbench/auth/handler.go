package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/common"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
)

const SessionCookie = "__Host-workbench_session"
const stateCookie = "__Host-workbench_oauth_state"
const sessionContextKey = "workbench.session"

type Handler struct {
	provider       IdentityProvider
	store          Store
	contributors   contributors.Repository
	frontendOrigin string
	enabled        bool
}

func NewHandler(provider IdentityProvider, store Store, repository contributors.Repository, origin string, enabled bool) *Handler {
	return &Handler{provider: provider, store: store, contributors: repository, frontendOrigin: origin, enabled: enabled}
}

func secret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", errors.New("secure randomness unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}
func validSecret(value string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(decoded) == 32
}
func cookie(c *gin.Context, name, value string, lifetime time.Duration) {
	maxAge := int(lifetime / time.Second)
	expires := time.Now().Add(lifetime)
	if lifetime < 0 {
		maxAge = -1
		expires = time.Unix(1, 0)
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge, Expires: expires})
}
func failure(c *gin.Context, status int, code, message string) {
	c.Header("Cache-Control", "no-store")
	common.APIErrorResponse(c, status, code, message, "")
	c.Abort()
}
func unavailable(c *gin.Context) {
	failure(c, 503, "service_unavailable", "Workbench authentication is temporarily unavailable.")
}

func (h *Handler) Enabled() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if !h.enabled {
			unavailable(c)
			return
		}
		c.Next()
	}
}

func (h *Handler) Begin(c *gin.Context) {
	state, err := secret()
	if err != nil {
		unavailable(c)
		return
	}
	binding, err := secret()
	if err != nil {
		unavailable(c)
		return
	}
	verifier, err := secret()
	if err != nil {
		unavailable(c)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	if err := h.store.PutState(ctx, state, OAuthState{BindingHash: hash(binding), Verifier: verifier, ExpiresAt: time.Now().Add(OAuthLifetime)}); err != nil {
		unavailable(c)
		return
	}
	cookie(c, stateCookie, binding, OAuthLifetime)
	c.Redirect(http.StatusFound, h.provider.AuthorizationURL(state, verifier))
}

func (h *Handler) redirect(c *gin.Context, code string) {
	target := h.frontendOrigin + "/auth/callback"
	if code != "" {
		target += "?error=" + url.QueryEscape(code)
	}
	c.Redirect(http.StatusSeeOther, target)
}

func (h *Handler) Callback(c *gin.Context) {
	state := c.Query("state")
	binding, err := c.Cookie(stateCookie)
	if err != nil || !validSecret(state) || !validSecret(binding) {
		failure(c, 400, "invalid_oauth_state", "The login request is invalid or expired.")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	record, err := h.store.ConsumeState(ctx, state, hash(binding))
	cancel()
	if errors.Is(err, ErrNotFound) {
		failure(c, 400, "invalid_oauth_state", "The login request is invalid or expired.")
		return
	}
	if err != nil {
		h.redirect(c, "service_unavailable")
		return
	}
	cookie(c, stateCookie, "", -time.Second)
	if c.Query("error") != "" {
		h.redirect(c, "oauth_failed")
		return
	}
	code := c.Query("code")
	if code == "" || len(code) > 2048 {
		h.redirect(c, "oauth_failed")
		return
	}
	identity, err := h.provider.Exchange(c.Request.Context(), code, record.Verifier)
	if err != nil {
		h.redirect(c, "oauth_failed")
		return
	}
	ctx, cancel = context.WithTimeout(c.Request.Context(), 5*time.Second)
	principal, err := h.contributors.FindActive(ctx, identity.ID)
	cancel()
	if errors.Is(err, contributors.ErrNotApproved) {
		h.redirect(c, "contributor_not_whitelisted")
		return
	}
	if err != nil {
		h.redirect(c, "service_unavailable")
		return
	}
	// Numeric identity authenticates the user; the approved login grants host authority.
	if !strings.EqualFold(identity.Login, principal.GitHubLogin) {
		h.redirect(c, "contributor_not_whitelisted")
		return
	}
	if err := h.issue(c, principal); err != nil {
		h.redirect(c, "service_unavailable")
		return
	}
	h.redirect(c, "")
}

func (h *Handler) issue(c *gin.Context, p contributors.Principal) error {
	token, err := secret()
	if err != nil {
		return err
	}
	csrf, err := secret()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	if old, err := c.Cookie(SessionCookie); err == nil && validSecret(old) {
		if err := h.store.DeleteSession(ctx, old); err != nil {
			return err
		}
	}
	record := Session{ContributorID: p.ID, GitHubUserID: p.GitHubUserID, GitHubLogin: p.GitHubLogin, CSRFToken: csrf, ExpiresAt: time.Now().Add(SessionLifetime)}
	if err := h.store.PutSession(ctx, token, record); err != nil {
		return err
	}
	cookie(c, SessionCookie, token, SessionLifetime)
	return nil
}

func (h *Handler) RequireSession() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := c.Cookie(SessionCookie)
		if err != nil || !validSecret(token) {
			failure(c, 401, "authentication_required", "Sign in to access this operation.")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		record, err := h.store.LoadSession(ctx, token)
		cancel()
		if errors.Is(err, ErrNotFound) {
			cookie(c, SessionCookie, "", -time.Second)
			failure(c, 401, "authentication_required", "Sign in to access this operation.")
			return
		}
		if err != nil {
			unavailable(c)
			return
		}
		ctx, cancel = context.WithTimeout(c.Request.Context(), 5*time.Second)
		principal, err := h.contributors.FindActive(ctx, record.GitHubUserID)
		cancel()
		if errors.Is(err, contributors.ErrNotApproved) || err == nil && (principal.ID != record.ContributorID || !strings.EqualFold(principal.GitHubLogin, record.GitHubLogin)) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			deleteErr := h.store.DeleteSession(ctx, token)
			cancel()
			cookie(c, SessionCookie, "", -time.Second)
			if deleteErr != nil {
				unavailable(c)
				return
			}
			failure(c, 403, "contributor_not_whitelisted", "This contributor is not approved.")
			return
		}
		if err != nil {
			unavailable(c)
			return
		}
		c.Set(sessionContextKey, record)
		c.Request = c.Request.WithContext(contributors.WithPrincipal(c.Request.Context(), principal))
		c.Next()
	}
}

func (h *Handler) CSRF() gin.HandlerFunc {
	return func(c *gin.Context) {
		value, ok := c.Get(sessionContextKey)
		record, typed := value.(Session)
		provided := c.GetHeader("X-CSRF-Token")
		if !ok || !typed || h.frontendOrigin == "" || c.GetHeader("Origin") != h.frontendOrigin || subtle.ConstantTimeCompare([]byte(provided), []byte(record.CSRFToken)) != 1 {
			failure(c, 403, "invalid_csrf", "A valid request origin and CSRF token are required.")
			return
		}
		c.Next()
	}
}

func (h *Handler) Session(c *gin.Context) {
	p, ok := contributors.FromContext(c.Request.Context())
	value, exists := c.Get(sessionContextKey)
	record, typed := value.(Session)
	if !ok || !exists || !typed {
		failure(c, 401, "authentication_required", "Sign in to access this operation.")
		return
	}
	common.WriteJSON(c, 200, gin.H{"user": p, "csrfToken": record.CSRFToken})
}
func (h *Handler) Logout(c *gin.Context) {
	token, err := c.Cookie(SessionCookie)
	if err != nil {
		failure(c, 401, "authentication_required", "Sign in to access this operation.")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	if err := h.store.DeleteSession(ctx, token); err != nil {
		unavailable(c)
		return
	}
	cookie(c, SessionCookie, "", -time.Second)
	c.Status(http.StatusNoContent)
}
