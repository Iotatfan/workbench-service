package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
)

type fakeRepository struct {
	items []Item
	err   error
	calls int
}

func (r *fakeRepository) List(context.Context) ([]Item, error) { return r.items, r.err }
func (r *fakeRepository) Create(_ context.Context, _ contributors.Principal, in Input, _ string) (Item, error) {
	r.calls++
	return Item{ID: "server-id", Name: in.Name, Description: in.Description, URL: in.URL, Category: in.Category, GitHubLogin: "owner", CreatedAt: time.Date(2026, 11, 9, 3, 0, 0, 0, time.UTC)}, r.err
}

func handlerEngine(r Repository) *gin.Engine {
	g := gin.New()
	h := NewHandler(NewService(r))
	g.GET("/tools", h.List)
	g.POST("/tools", func(c *gin.Context) {
		c.Request = c.Request.WithContext(contributors.WithPrincipal(c.Request.Context(), contributors.Principal{ID: "contributor", GitHubUserID: "42", GitHubLogin: "Owner"}))
		c.Next()
	}, h.Create)
	return g
}

func TestHandlerList(t *testing.T) {
	for _, tc := range []struct {
		name       string
		repository *fakeRepository
		status     int
		body       string
	}{
		{"empty", &fakeRepository{}, 200, `{"tools":[]}`},
		{"unavailable", &fakeRepository{err: errors.New("database offline")}, 503, `"code":"service_unavailable"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handlerEngine(tc.repository).ServeHTTP(w, httptest.NewRequest("GET", "/tools", nil))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.body) || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%d %s %v", w.Code, w.Body, w.Header())
			}
		})
	}
}

func TestCreateRequiresContributorIdentity(t *testing.T) {
	r := &fakeRepository{}
	h := NewHandler(NewService(r))
	g := gin.New()
	g.POST("/tools", h.Create)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("POST", "/tools", strings.NewReader(`{}`)))
	if w.Code != 401 || r.calls != 0 {
		t.Fatalf("anonymous handler invocation: %d calls=%d", w.Code, r.calls)
	}
	if _, err := NewService(r).Create(context.Background(), contributors.Principal{}, Input{}); !errors.Is(err, contributors.ErrUnauthenticated) || r.calls != 0 {
		t.Fatalf("anonymous service invocation accepted: %v", err)
	}
}

func TestHandlerCreate(t *testing.T) {
	valid := `{"name":" Tool ","url":"https://owner.github.io","category":"Developer"}`
	external := strings.Replace(valid, "owner.github.io", "Tools.Example.COM:443", 1)
	for _, tc := range []struct {
		name, body string
		err        error
		status     int
		code       string
		calls      int
	}{
		{"created", valid, nil, 201, "", 1},
		{"approved external", external, nil, 201, "", 1},
		{"malformed", "{", nil, 400, "invalid_input", 0},
		{"empty", "", nil, 400, "invalid_input", 0},
		{"null", "null", nil, 400, "invalid_input", 0},
		{"array", "[]", nil, 400, "invalid_input", 0},
		{"unknown field", strings.TrimSuffix(valid, "}") + `,"sourceId":"forged"}`, nil, 400, "invalid_input", 0},
		{"case variant field", strings.Replace(valid, `"name"`, `"Name"`, 1), nil, 400, "invalid_input", 0},
		{"duplicate field", strings.TrimSuffix(valid, "}") + `,"name":"other"}`, nil, 400, "invalid_input", 0},
		{"null description", strings.TrimSuffix(valid, "}") + `,"description":null}`, nil, 400, "invalid_input", 0},
		{"multiple documents", valid + ` {}`, nil, 400, "invalid_input", 0},
		{"invalid metadata", `{"name":"","url":"https://owner.github.io","category":"Dev"}`, nil, 400, "invalid_input", 0},
		{"oversize", strings.Repeat(" ", MaxBodyBytes+1), nil, 413, "payload_too_large", 0},
		{"different owner", strings.Replace(valid, "owner.github.io", "other.github.io", 1), nil, 403, "source_not_whitelisted", 0},
		{"unapproved external", external, ErrSourceNotWhitelisted, 403, "source_not_whitelisted", 1},
		{"invalid external", strings.Replace(external, ":443", ":8443", 1), nil, 400, "invalid_input", 0},
		{"duplicate", valid, &DuplicateError{ToolID: "existing"}, 409, "tool_already_exists", 1},
		{"offline", valid, errors.New("database offline"), 503, "service_unavailable", 1},
		{"revoked contributor", valid, contributors.ErrNotApproved, 403, "contributor_not_whitelisted", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRepository{err: tc.err}
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/tools", strings.NewReader(tc.body))
			req.ContentLength = -1
			handlerEngine(r).ServeHTTP(w, req)
			if w.Code != tc.status || r.calls != tc.calls {
				t.Fatalf("status %d calls %d: %s", w.Code, r.calls, w.Body)
			}
			var response map[string]json.RawMessage
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if tc.code != "" && !strings.Contains(string(response["error"]), `"code":"`+tc.code+`"`) {
				t.Fatal(w.Body)
			}
			if tc.status == 409 && !strings.Contains(string(response["error"]), `"toolId":"existing"`) {
				t.Fatal(w.Body)
			}
			if tc.status == 201 {
				var result Item
				if err := json.Unmarshal(response["tool"], &result); err != nil {
					t.Fatal(err)
				}
				wantURL := "https://owner.github.io/"
				if tc.body == external {
					wantURL = "https://tools.example.com/"
				}
				if result.Name != "Tool" || result.Description != "" || result.ID != "server-id" || result.URL != wantURL || result.GitHubLogin != "owner" || result.CreatedAt.IsZero() {
					t.Fatalf("%+v", result)
				}
			}
		})
	}
}
