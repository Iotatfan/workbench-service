package server

import (
	"net/http/httptest"
	"testing"

	"github.com/iotatfan/workbench-service/internal/config"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestStandaloneRouterDoesNotNeedCollectionServices(t *testing.T) {
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=localhost user=test dbname=test", PreferSimpleProtocol: true}), &gorm.Config{DisableAutomaticPing: true, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	srv := New(&config.Config{Server: config.ServerConfig{Port: 8080}}, db, client)
	if srv.Addr != ":8080" || srv.ReadTimeout == 0 || srv.WriteTimeout == 0 {
		t.Fatal("server lifecycle settings missing")
	}
	for _, path := range []string{"/admin/token", "/collection", "/shortlink/example"} {
		w := httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatalf("collection route registered: %s => %d", path, w.Code)
		}
	}
}
