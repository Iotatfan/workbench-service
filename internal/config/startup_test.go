package config

import (
	"os"
	"testing"
)

func TestStandaloneEnvironmentAndPortPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, railwayPort, serverPort string
		want                          int
		invalid                       bool
	}{
		{"default", "", "", 8080, false},
		{"configured", "", "9090", 9090, false},
		{"railway wins", "7070", "9090", 7070, false},
		{"invalid railway", "invalid", "9090", 0, true},
		{"out of range", "65536", "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			for _, key := range []string{"JWT_SECRET", "JWT_ISSUER", "JWT_AUDIENCE", "JWT_REQUIRED_ROLE", "ADMIN_PASSWORD", "CLOUDINARY_NAME", "CLOUDINARY_KEY", "CLOUDINARY_SECRET", "WORKBENCH_FRONTEND_ORIGIN", "WORKBENCH_GITHUB_CLIENT_ID", "WORKBENCH_GITHUB_CLIENT_SECRET", "WORKBENCH_GITHUB_CALLBACK_URL"} {
				t.Setenv(key, "")
			}
			t.Setenv("PORT", tc.railwayPort)
			t.Setenv("SERVER_PORT", tc.serverPort)
			t.Setenv("POSTGRES_HOST", "localhost")
			t.Setenv("POSTGRES_PORT", "5432")
			t.Setenv("POSTGRES_USER", "workbench_runtime")
			t.Setenv("POSTGRES_DBNAME", "shared")
			t.Setenv("REDIS_HOST", "localhost")
			t.Setenv("REDIS_PORT", "6379")
			t.Setenv("REDIS_DATABASE", "2")
			cfg, err := Load()
			if tc.invalid {
				if err == nil {
					t.Fatal("invalid port accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Server.Port != tc.want || cfg.Postgres.User != "workbench_runtime" || cfg.Redis.Database != 2 {
				t.Fatalf("configuration mismatch: port=%d user=%s redis db=%d", cfg.Server.Port, cfg.Postgres.User, cfg.Redis.Database)
			}
			if _, err := os.Stat("config.yml"); !os.IsNotExist(err) {
				t.Fatal("environment-only startup created a configuration file")
			}
		})
	}
}

func TestConfiguredFilePortFallback(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PORT", "")
	t.Setenv("SERVER_PORT", "")
	if err := os.WriteFile("config.yml", []byte("server:\n  port: 8181\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 8181 {
		t.Fatalf("file port lost: %d", cfg.Server.Port)
	}
}
