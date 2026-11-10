package middleware

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestWorkbenchLogsRedactAuthenticationMaterial(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	g := gin.New()
	g.Use(RequestLogger(), SafeRecovery())
	g.GET("/api/workbench/v1/auth/github/callback", func(*gin.Context) { panic("secret-panic-value") })
	req := httptest.NewRequest("GET", "/api/workbench/v1/auth/github/callback?code=secret-oauth-code&state=secret-state", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-workbench_session", Value: "secret-session"})
	req.Header.Set("Authorization", "Bearer secret-admin")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 500 {
		t.Fatal(w.Code)
	}
	for _, secret := range []string{"secret-oauth-code", "secret-state", "secret-session", "secret-admin", "secret-panic-value"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("secret leaked: %s", secret)
		}
	}
	if !strings.Contains(logs.String(), "status=500") {
		t.Fatal("request metadata not logged")
	}
}
