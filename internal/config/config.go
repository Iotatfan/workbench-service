package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"errors"
	"github.com/spf13/viper"
	"golang.org/x/net/publicsuffix"
	"strconv"
)

type ServerConfig struct {
	Port int `mapstructure:"port" yaml:"port"`
}

type PostgresConfig struct {
	Host     string `mapstructure:"host" yaml:"host"`
	Port     int    `mapstructure:"port" yaml:"port"`
	User     string `mapstructure:"user" yaml:"user"`
	Password string `mapstructure:"password" yaml:"password"`
	DBName   string `mapstructure:"dbname" yaml:"dbname"`
}

type RedisConfig struct {
	Host     string `mapstructure:"host" yaml:"host"`
	Password string `mapstructure:"password" yaml:"password"`
	Database int    `mapstructure:"database" yaml:"database"`
	Port     int    `mapstructure:"port" yaml:"port"`
}

type Config struct {
	Workbench WorkbenchConfig `mapstructure:"workbench" yaml:"workbench"`
	Server    ServerConfig    `mapstructure:"server" yaml:"server"`
	Postgres  PostgresConfig  `mapstructure:"postgres" yaml:"postgres"`
	Redis     RedisConfig     `mapstructure:"redis" yaml:"redis"`
}

type WorkbenchConfig struct {
	FrontendOrigin string       `mapstructure:"frontend_origin" yaml:"frontend_origin"`
	TrustedProxies []string     `mapstructure:"trusted_proxies" yaml:"trusted_proxies"`
	GitHub         GitHubConfig `mapstructure:"github" yaml:"github"`
}

type GitHubConfig struct {
	ClientID     string `mapstructure:"client_id" yaml:"client_id"`
	ClientSecret string `mapstructure:"client_secret" yaml:"client_secret"`
	CallbackURL  string `mapstructure:"callback_url" yaml:"callback_url"`
}

func (c GitHubConfig) Enabled() bool {
	return c.ClientID != "" && c.ClientSecret != "" && c.CallbackURL != ""
}

var AppConfig *Config

// Load accepts an optional config.yml and explicit environment overrides. It
// never creates a configuration file or requires collection-service credentials.
func Load() (*Config, error) {
	v := viper.New()
	v.SetConfigName("config")
	v.SetConfigType("yml")
	v.AddConfigPath(".")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	v.SetDefault("server.port", 8080)
	v.SetDefault("postgres.port", 5432)
	v.SetDefault("redis.host", "localhost")
	v.SetDefault("redis.port", 6379)
	v.SetDefault("redis.database", 0)
	for _, key := range []string{
		"server.port", "postgres.host", "postgres.port", "postgres.user", "postgres.password", "postgres.dbname",
		"redis.host", "redis.port", "redis.password", "redis.database",
		"workbench.frontend_origin", "workbench.trusted_proxies", "workbench.github.client_id",
		"workbench.github.client_secret", "workbench.github.callback_url",
	} {
		if err := v.BindEnv(key); err != nil {
			return nil, errors.New("bind configuration environment failed")
		}
	}
	if err := v.ReadInConfig(); err != nil {
		var missing viper.ConfigFileNotFoundError
		if !errors.As(err, &missing) {
			return nil, errors.New("read configuration failed")
		}
	}
	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, errors.New("decode configuration failed")
	}
	if port := os.Getenv("PORT"); port != "" {
		parsed, err := strconv.Atoi(port)
		if err != nil {
			return nil, errors.New("PORT must be a valid TCP port")
		}
		cfg.Server.Port = parsed
	}
	if cfg.Server.Port < 1 || cfg.Server.Port > 65535 {
		return nil, errors.New("server port must be between 1 and 65535")
	}
	if cfg.Postgres.Port < 1 || cfg.Postgres.Port > 65535 || cfg.Redis.Port < 1 || cfg.Redis.Port > 65535 {
		return nil, errors.New("database ports must be between 1 and 65535")
	}
	if cfg.Redis.Database < 0 {
		return nil, errors.New("redis.database must not be negative")
	}
	if err := Validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func InitConfig() error {
	cfg, err := Load()
	if err != nil {
		return err
	}
	AppConfig = cfg
	return nil
}

func GetConfig() *Config { return AppConfig }

func Validate(cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("configuration is nil")
	}
	if err := validateWorkbenchGitHub(cfg.Workbench); err != nil {
		return err
	}
	if origin := cfg.Workbench.FrontendOrigin; origin != "" {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(origin, "#") {
			return fmt.Errorf("workbench.frontend_origin must be an exact HTTP or HTTPS origin without a path")
		}
	}
	for _, proxy := range cfg.Workbench.TrustedProxies {
		if net.ParseIP(proxy) == nil {
			if _, _, err := net.ParseCIDR(proxy); err != nil {
				return fmt.Errorf("workbench.trusted_proxies must contain IP addresses or CIDRs")
			}
		}
	}
	return nil
}

func validateWorkbenchGitHub(cfg WorkbenchConfig) error {
	g := cfg.GitHub
	if g.ClientID == "" && g.ClientSecret == "" && g.CallbackURL == "" {
		return nil
	}
	if strings.TrimSpace(g.ClientID) == "" || strings.TrimSpace(g.ClientSecret) == "" || strings.TrimSpace(g.CallbackURL) == "" {
		return fmt.Errorf("all workbench.github settings are required when GitHub login is enabled")
	}
	frontend, err := url.Parse(cfg.FrontendOrigin)
	if err != nil || frontend.Scheme != "https" || frontend.Hostname() == "" {
		return fmt.Errorf("GitHub login requires an HTTPS workbench.frontend_origin")
	}
	callback, err := url.Parse(g.CallbackURL)
	if err != nil || callback.Scheme != "https" || callback.Hostname() == "" || callback.User != nil || callback.Path != "/api/workbench/v1/auth/github/callback" || callback.RawQuery != "" || callback.ForceQuery || strings.Contains(g.CallbackURL, "#") || callback.String() != g.CallbackURL {
		return fmt.Errorf("workbench.github.callback_url must be the exact HTTPS GitHub callback route")
	}
	frontHost, backHost := strings.ToLower(frontend.Hostname()), strings.ToLower(callback.Hostname())
	if frontHost != backHost {
		if net.ParseIP(frontHost) != nil || net.ParseIP(backHost) != nil {
			return fmt.Errorf("Workbench frontend and callback IP addresses must match")
		}
		frontSite, frontErr := publicsuffix.EffectiveTLDPlusOne(frontHost)
		backSite, backErr := publicsuffix.EffectiveTLDPlusOne(backHost)
		if frontErr != nil || backErr != nil || frontSite != backSite {
			return fmt.Errorf("Workbench frontend and GitHub callback must share the same parent site")
		}
	}
	return nil
}
