package database

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/iotatfan/workbench-service/internal/config"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open shares only Workbench's configured database, never another service's
// configuration. URL encoding handles credentials without interpolating a DSN.
func Open(ctx context.Context, cfg config.PostgresConfig) (*gorm.DB, error) {
	dsn := url.URL{Scheme: "postgres", Host: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), Path: "/" + cfg.DBName, User: url.UserPassword(cfg.User, cfg.Password)}
	query := url.Values{"connect_timeout": {"5"}}
	dsn.RawQuery = query.Encode()
	db, err := gorm.Open(postgres.Open(dsn.String()), &gorm.Config{TranslateError: true, DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, errors.New("open PostgreSQL failed")
	}
	pool, err := db.DB()
	if err != nil {
		return nil, errors.New("initialize PostgreSQL pool failed")
	}
	pool.SetMaxOpenConns(25)
	pool.SetMaxIdleConns(10)
	pool.SetConnMaxLifetime(30 * time.Minute)
	pool.SetConnMaxIdleTime(5 * time.Minute)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.PingContext(pingCtx); err != nil {
		pool.Close()
		return nil, errors.New("connect to PostgreSQL failed")
	}
	return db, nil
}
