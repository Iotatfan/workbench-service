package main

import (
	"context"
	"errors"
	"log"

	"github.com/iotatfan/workbench-service/internal/config"
	"github.com/iotatfan/workbench-service/migrations"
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
		return errors.New("initialize migration pool failed")
	}
	defer pool.Close()
	return migrations.Workbench(context.Background(), db)
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
	log.Print("Workbench migrations complete")
}
