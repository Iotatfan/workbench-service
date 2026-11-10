package ratelimit

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
)

type fakeLimiter struct {
	allowed bool
	err     error
}

func (l fakeLimiter) Allow(context.Context, Policy, string) (bool, error) {
	return l.allowed, l.err
}
func (l fakeLimiter) AllowContributor(context.Context, string) (bool, error) { return l.allowed, l.err }

func TestLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limiter fakeLimiter
		body    string
		status  int
		code    string
	}{
		{"allowed", fakeLimiter{allowed: true}, "", 204, ""},
		{"throttled", fakeLimiter{}, "", 429, "rate_limited"},
		{"offline", fakeLimiter{err: errors.New("redis offline")}, "", 503, "service_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := gin.New()
			g.GET("/", Limit(tc.limiter, Catalog, nil), func(c *gin.Context) { c.Status(204) })
			w := httptest.NewRecorder()
			g.ServeHTTP(w, httptest.NewRequest("GET", "/", strings.NewReader(tc.body)))
			if w.Code != tc.status || tc.code != "" && !strings.Contains(w.Body.String(), tc.code) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if tc.status == 429 && w.Header().Get("Retry-After") == "" {
				t.Fatal("missing retry header")
			}
		})
	}
}

func TestClientIP(t *testing.T) {
	for _, tc := range []struct {
		name, remote, forwarded string
		proxies                 []string
		want                    string
	}{
		{"untrusted", "10.0.0.2:123", "1.2.3.4", nil, "10.0.0.2"},
		{"trusted chain", "10.0.0.2:123", "1.2.3.4, 10.0.0.3", []string{"10.0.0.0/24"}, "1.2.3.4"},
		{"spoof prefix", "10.0.0.2:123", "8.8.8.8, 1.2.3.4", []string{"10.0.0.2"}, "1.2.3.4"},
		{"invalid header", "10.0.0.2:123", "garbage", []string{"10.0.0.2"}, "10.0.0.2"},
		{"ipv6", "[::1]:123", "1.2.3.4", []string{"::1"}, "1.2.3.4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := clientIP(tc.remote, tc.forwarded, tc.proxies); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
}

func TestContributorLimit(t *testing.T) {
	for _, tc := range []struct {
		name      string
		principal bool
		limiter   fakeLimiter
		status    int
	}{
		{"anonymous", false, fakeLimiter{allowed: true}, 401},
		{"allowed", true, fakeLimiter{allowed: true}, 204},
		{"throttled", true, fakeLimiter{}, 429},
		{"unavailable", true, fakeLimiter{err: errors.New("offline")}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := gin.New()
			g.POST("/", func(c *gin.Context) {
				if tc.principal {
					c.Request = c.Request.WithContext(contributors.WithPrincipal(c.Request.Context(), contributors.Principal{ID: "id", GitHubUserID: "42"}))
				}
				c.Next()
			}, Contributor(tc.limiter), func(c *gin.Context) { c.Status(204) })
			w := httptest.NewRecorder()
			g.ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
			if w.Code != tc.status {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
}
