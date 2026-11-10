package ratelimit

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/common"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
)

const (
	Window             = time.Minute
	RedisTimeout       = 2 * time.Second
	ReadClientLimit    = 30
	ReadGlobalLimit    = 300
	WriteClientLimit   = 10
	WriteGlobalLimit   = 100
	SessionClientLimit = 60
	SessionGlobalLimit = 600
	AuthClientLimit    = 10
	AuthGlobalLimit    = 100
	ContributorLimit   = 10
)

type Policy struct {
	Scope             string
	PerClient, Global int
}

var (
	Catalog    = Policy{"catalog", ReadClientLimit, ReadGlobalLimit}
	Submission = Policy{"submissions", WriteClientLimit, WriteGlobalLimit}
	Session    = Policy{"session", SessionClientLimit, SessionGlobalLimit}
	Login      = Policy{"login", AuthClientLimit, AuthGlobalLimit}
	Callback   = Policy{"callback", AuthClientLimit, AuthGlobalLimit}
	Logout     = Policy{"logout", AuthClientLimit, AuthGlobalLimit}
)

type Limiter interface {
	Allow(context.Context, Policy, string) (bool, error)
	AllowContributor(context.Context, string) (bool, error)
}

// Limit trusts forwarding headers only from explicitly configured peers.
// Empty trustedProxies uses the socket peer, including behind Railway's proxy.
func Limit(limiter Limiter, policy Policy, trustedProxies []string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(c.Request.Context(), RedisTimeout)
		defer cancel()
		client := clientIP(c.Request.RemoteAddr, c.GetHeader("X-Forwarded-For"), trustedProxies)
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(client)))
		allowed, err := limiter.Allow(ctx, policy, key)
		if err != nil {
			common.APIErrorResponse(c, 503, "service_unavailable", "Request controls are temporarily unavailable.", "")
			c.Abort()
			return
		}
		if !allowed {
			c.Header("Retry-After", "60")
			common.APIErrorResponse(c, 429, "rate_limited", "Request rate limit exceeded.", "")
			c.Abort()
			return
		}
		c.Next()
	}
}

func Contributor(limiter Limiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, ok := contributors.FromContext(c.Request.Context())
		if !ok {
			common.APIErrorResponse(c, 401, "authentication_required", "Sign in to submit a tool.", "")
			c.Abort()
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), RedisTimeout)
		defer cancel()
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(p.ID)))
		allowed, err := limiter.AllowContributor(ctx, key)
		if err != nil {
			common.APIErrorResponse(c, 503, "service_unavailable", "Request controls are temporarily unavailable.", "")
			c.Abort()
			return
		}
		if !allowed {
			c.Header("Retry-After", "60")
			common.APIErrorResponse(c, 429, "rate_limited", "Submission rate limit exceeded.", "")
			c.Abort()
			return
		}
		c.Next()
	}
}

func clientIP(remote, forwarded string, proxies []string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return "unknown"
	}
	peer := net.ParseIP(host)
	if peer == nil {
		return "unknown"
	}
	trusted := func(ip net.IP) bool {
		for _, proxy := range proxies {
			if ip.Equal(net.ParseIP(proxy)) {
				return true
			}
			if _, network, err := net.ParseCIDR(proxy); err == nil && network.Contains(ip) {
				return true
			}
		}
		return false
	}
	if !trusted(peer) || len(forwarded) > 4096 {
		return peer.String()
	}
	chain := strings.Split(forwarded, ",")
	for i := len(chain) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(chain[i]))
		if ip == nil {
			return peer.String()
		}
		if !trusted(ip) || i == 0 {
			return ip.String()
		}
	}
	return peer.String()
}
