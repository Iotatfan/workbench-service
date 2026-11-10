package config

import (
	"os"
	"testing"

	"github.com/spf13/viper"
)

func TestValidateWorkbench(t *testing.T) {
	for _, tc := range []struct {
		name      string
		workbench WorkbenchConfig
		valid     bool
	}{
		{"disabled", WorkbenchConfig{}, true},
		{"origin and proxy", WorkbenchConfig{FrontendOrigin: "https://workbench.example", TrustedProxies: []string{"10.0.0.0/24", "::1"}}, true},
		{"localhost", WorkbenchConfig{FrontendOrigin: "http://localhost:5173"}, true},
		{"wildcard", WorkbenchConfig{FrontendOrigin: "*"}, false},
		{"path", WorkbenchConfig{FrontendOrigin: "https://workbench.example/"}, false},
		{"credentials", WorkbenchConfig{FrontendOrigin: "https://user@workbench.example"}, false},
		{"query", WorkbenchConfig{FrontendOrigin: "https://workbench.example?x=1"}, false},
		{"empty fragment", WorkbenchConfig{FrontendOrigin: "https://workbench.example#"}, false},
		{"bad proxy", WorkbenchConfig{TrustedProxies: []string{"railway.example"}}, false},
		{"oauth enabled", WorkbenchConfig{FrontendOrigin: "https://workbench.example.com", GitHub: GitHubConfig{ClientID: "test", ClientSecret: "test", CallbackURL: "https://api.example.com/api/workbench/v1/auth/github/callback"}}, true},
		{"oauth partial", WorkbenchConfig{GitHub: GitHubConfig{ClientID: "test"}}, false},
		{"oauth requires https frontend", WorkbenchConfig{FrontendOrigin: "http://localhost:5173", GitHub: GitHubConfig{ClientID: "test", ClientSecret: "test", CallbackURL: "https://localhost/api/workbench/v1/auth/github/callback"}}, false},
		{"oauth cross site", WorkbenchConfig{FrontendOrigin: "https://workbench.example.com", GitHub: GitHubConfig{ClientID: "test", ClientSecret: "test", CallbackURL: "https://api.railway.app/api/workbench/v1/auth/github/callback"}}, false},
		{"oauth different IPs", WorkbenchConfig{FrontendOrigin: "https://127.0.0.1", GitHub: GitHubConfig{ClientID: "test", ClientSecret: "test", CallbackURL: "https://192.0.0.1/api/workbench/v1/auth/github/callback"}}, false},
		{"oauth callback query", WorkbenchConfig{FrontendOrigin: "https://workbench.example.com", GitHub: GitHubConfig{ClientID: "test", ClientSecret: "test", CallbackURL: "https://api.example.com/api/workbench/v1/auth/github/callback?return=evil"}}, false},
		{"oauth callback path", WorkbenchConfig{FrontendOrigin: "https://workbench.example.com", GitHub: GitHubConfig{ClientID: "test", ClientSecret: "test", CallbackURL: "https://api.example.com/wrong"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{Workbench: tc.workbench}
			if err := Validate(cfg); (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
		})
	}
}

func TestWorkbenchEnvironmentOverridesWithoutYAMLKeys(t *testing.T) {
	t.Chdir(t.TempDir())
	previous := AppConfig
	viper.Reset()
	t.Cleanup(func() { AppConfig = previous; viper.Reset() })
	// Test-only credentials; no application configuration is read.
	body := "server:\n  port: 8080\n"
	if err := os.WriteFile("config.yml", []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WORKBENCH_FRONTEND_ORIGIN", "https://workbench.example")
	t.Setenv("WORKBENCH_TRUSTED_PROXIES", "10.0.0.0/24,::1")
	t.Setenv("WORKBENCH_GITHUB_CLIENT_ID", "test-client")
	t.Setenv("WORKBENCH_GITHUB_CLIENT_SECRET", "test-secret")
	t.Setenv("WORKBENCH_GITHUB_CALLBACK_URL", "https://workbench.example/api/workbench/v1/auth/github/callback")
	if err := InitConfig(); err != nil {
		t.Fatal(err)
	}
	if AppConfig.Workbench.FrontendOrigin != "https://workbench.example" || len(AppConfig.Workbench.TrustedProxies) != 2 {
		t.Fatalf("environment overrides not loaded: %+v", AppConfig.Workbench)
	}
	if !AppConfig.Workbench.GitHub.Enabled() || AppConfig.Workbench.GitHub.ClientID != "test-client" {
		t.Fatal("GitHub environment configuration not loaded")
	}
}
