package cache

import (
	"testing"

	"github.com/iotatfan/workbench-service/internal/config"
)

func TestNewClientPreservesSharedRedisDatabase(t *testing.T) {
	client := NewClient(config.RedisConfig{Host: "localhost", Port: 6379, Database: 3})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	options := client.Options()
	if options.Addr != "localhost:6379" || options.DB != 3 {
		t.Fatalf("Redis target changed: %s database=%d", options.Addr, options.DB)
	}
}
