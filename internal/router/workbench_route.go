package router

import (
	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/workbench/auth"
	"github.com/iotatfan/workbench-service/internal/workbench/ratelimit"
	"github.com/iotatfan/workbench-service/internal/workbench/tools"
)

func SetWorkbenchRoutes(g *gin.Engine, h *tools.Handler, a *auth.Handler, limiter ratelimit.Limiter, proxies []string) {
	limit := func(policy ratelimit.Policy) gin.HandlerFunc { return ratelimit.Limit(limiter, policy, proxies) }
	g.GET("/api/workbench/v1/tools", limit(ratelimit.Catalog), h.List)
	g.POST("/api/workbench/v1/tools", tools.BodyLimit(), limit(ratelimit.Submission), a.Enabled(), a.RequireSession(), a.CSRF(), ratelimit.Contributor(limiter), h.Create)
	g.GET("/api/workbench/v1/auth/github", limit(ratelimit.Login), a.Enabled(), a.Begin)
	g.GET("/api/workbench/v1/auth/github/callback", limit(ratelimit.Callback), a.Enabled(), a.Callback)
	g.GET("/api/workbench/v1/auth/session", limit(ratelimit.Session), a.Enabled(), a.RequireSession(), a.Session)
	g.POST("/api/workbench/v1/auth/logout", limit(ratelimit.Logout), a.Enabled(), a.RequireSession(), a.CSRF(), a.Logout)
}
