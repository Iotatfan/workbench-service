package router

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/config"
	"github.com/iotatfan/workbench-service/internal/middleware"
	"github.com/iotatfan/workbench-service/internal/workbench/auth"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
	"github.com/iotatfan/workbench-service/internal/workbench/ratelimit"
	"github.com/iotatfan/workbench-service/internal/workbench/tools"
)

type routeLimiter struct {
	allowed bool
	err     error
	calls   int
}

type routeRepository struct{ reads int }

func (r *routeRepository) List(context.Context) ([]tools.Item, error) {
	r.reads++
	return []tools.Item{}, nil
}
func (r *routeRepository) Create(context.Context, contributors.Principal, tools.Input, string) (tools.Item, error) {
	return tools.Item{}, errors.New("write should require authentication")
}

func (l *routeLimiter) Allow(context.Context, ratelimit.Policy, string) (bool, error) {
	l.calls++
	return l.allowed, l.err
}
func (l *routeLimiter) AllowContributor(context.Context, string) (bool, error) {
	return l.allowed, l.err
}

func TestWorkbenchRoutesAndCORS(t *testing.T) {
	previous := config.AppConfig
	config.AppConfig = &config.Config{Workbench: config.WorkbenchConfig{FrontendOrigin: "https://workbench.example"}}
	t.Cleanup(func() { config.AppConfig = previous })
	limiter := &routeLimiter{allowed: true}
	g := gin.New()
	g.Use(middleware.CORS(config.GetConfig().Workbench.FrontendOrigin))
	a := auth.NewHandler(nil, nil, nil, config.AppConfig.Workbench.FrontendOrigin, true)
	repository := &routeRepository{}
	SetWorkbenchRoutes(g, tools.NewHandler(tools.NewService(repository)), a, limiter, nil)
	expected := map[string]bool{
		"GET /api/workbench/v1/tools": true, "POST /api/workbench/v1/tools": true,
		"GET /api/workbench/v1/auth/github": true, "GET /api/workbench/v1/auth/github/callback": true,
		"GET /api/workbench/v1/auth/session": true, "POST /api/workbench/v1/auth/logout": true,
	}
	if len(g.Routes()) != len(expected) {
		t.Fatal(g.Routes())
	}
	for _, route := range g.Routes() {
		if !expected[route.Method+" "+route.Path] {
			t.Fatal(route)
		}
	}
	for _, origin := range []string{"https://workbench.example", "https://evil.example", ""} {
		req := httptest.NewRequest("OPTIONS", "/api/workbench/v1/tools", nil)
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != 204 || limiter.calls != 0 {
			t.Fatalf("preflight consumed quota: %d %d", w.Code, limiter.calls)
		}
		allowed := w.Header().Get("Access-Control-Allow-Origin")
		if origin == config.AppConfig.Workbench.FrontendOrigin {
			if allowed != origin || w.Header().Get("Access-Control-Allow-Credentials") != "true" || !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "X-CSRF-Token") {
				t.Fatal(w.Header())
			}
		} else if allowed != "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatal(w.Header())
		}
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/api/workbench/v1/tools", nil))
	if w.Code != 200 || repository.reads != 1 || strings.TrimSpace(w.Body.String()) != `{"tools":[]}` {
		t.Fatalf("anonymous catalog blocked: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/workbench/v1/tools", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer admin-jwt")
	g.ServeHTTP(w, req)
	if w.Code != 401 || !strings.Contains(w.Body.String(), "authentication_required") {
		t.Fatalf("admin token or anonymous write accepted: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		name    string
		err     error
		allowed bool
		status  int
		code    string
	}{
		{"throttled", nil, false, 429, "rate_limited"}, {"redis offline", errors.New("offline"), false, 503, "service_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limiter.allowed, limiter.err = tc.allowed, tc.err
			w := httptest.NewRecorder()
			g.ServeHTTP(w, httptest.NewRequest("GET", "/api/workbench/v1/tools", nil))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if repository.reads != 1 {
				t.Fatal("denied request reached catalog persistence")
			}
		})
	}
}
