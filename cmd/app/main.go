package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/iotatfan/workbench-service/internal/config"
	"github.com/iotatfan/workbench-service/internal/server"
	"github.com/iotatfan/workbench-service/pkg/cache"
	"github.com/iotatfan/workbench-service/pkg/database"
)

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := database.Open(context.Background(), cfg.Postgres)
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return errors.New("initialize database pool failed")
	}
	defer pool.Close()
	client := cache.NewClient(cfg.Redis)
	defer client.Close()
	srv := server.New(cfg, db, client)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failures := make(chan error, 1)
	go func() { log.Printf("listening on %s", srv.Addr); failures <- srv.ListenAndServe() }()
	select {
	case err := <-failures:
		if !errors.Is(err, http.ErrServerClosed) {
			return errors.New("HTTP server failed")
		}
		return nil
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			if closeErr := srv.Close(); closeErr != nil {
				log.Print("HTTP server close failed")
			}
			return errors.New("graceful shutdown failed")
		}
		return nil
	}
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
