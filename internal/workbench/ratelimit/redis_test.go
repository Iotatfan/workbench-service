//go:build integration

package ratelimit

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestWorkbenchSubmissionLimits(t *testing.T) {
	address := os.Getenv("WORKBENCH_TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("WORKBENCH_TEST_REDIS_ADDR is not set")
	}
	client := redis.NewClient(&redis.Options{Addr: address})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal("connect to test Redis:", err)
	}
	// A dedicated empty instance prevents interference with operational limits.
	size, err := client.DBSize(ctx).Result()
	if err != nil {
		t.Fatal(err)
	}
	if size != 0 {
		t.Fatal("test requires a dedicated empty Redis database")
	}
	r := &RedisLimiter{client: client}
	keys := []string{"workbench:{submissions}:global", "workbench:{submissions}:client:one"}
	for i := 0; i < 120; i++ {
		keys = append(keys, fmt.Sprintf("workbench:{submissions}:client:client-%d", i))
	}
	t.Cleanup(func() {
		if err := client.Del(ctx, keys...).Err(); err != nil {
			t.Error(err)
		}
	})
	for i := 0; i < 11; i++ {
		allowed, err := r.Allow(ctx, Submission, "one")
		if err != nil || allowed != (i < 10) {
			t.Fatalf("per-client request %d: %v %v", i, allowed, err)
		}
	}
	// Ten accepted requests above leave exactly ninety global slots.
	results := make(chan bool, 120)
	var wg sync.WaitGroup
	for i := 0; i < 120; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			allowed, err := r.Allow(ctx, Submission, fmt.Sprintf("client-%d", i))
			if err != nil {
				t.Error(err)
			}
			results <- allowed
		}(i)
	}
	wg.Wait()
	close(results)
	accepted := 0
	for allowed := range results {
		if allowed {
			accepted++
		}
	}
	if accepted != 90 {
		t.Fatalf("global accepted %d, want 90", accepted)
	}
	for _, key := range keys {
		ttl, err := client.TTL(ctx, key).Result()
		if err != nil {
			t.Fatal(err)
		}
		if ttl == -1 {
			t.Fatalf("unbounded key %s", key)
		}
	}
	// Simulate a required-service outage; it must never approve a request.
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if allowed, err := r.Allow(ctx, Submission, "offline"); err == nil || allowed {
		t.Fatalf("outage approved: %v %v", allowed, err)
	}
	// Reopen only for the registered cleanup.
	client = redis.NewClient(&redis.Options{Addr: address})
	r.client = client
}

func TestWorkbenchCatalogAndIndependentBudgets(t *testing.T) {
	address := os.Getenv("WORKBENCH_TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("WORKBENCH_TEST_REDIS_ADDR is not set")
	}
	client := redis.NewClient(&redis.Options{Addr: address})
	ctx := context.Background()
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	size, err := client.DBSize(ctx).Result()
	if err != nil {
		t.Fatal(err)
	}
	if size != 0 {
		t.Fatal("test requires a dedicated empty Redis")
	}
	var keys []string
	t.Cleanup(func() {
		if len(keys) > 0 {
			if err := client.Del(ctx, keys...).Err(); err != nil {
				t.Error(err)
			}
		}
	})
	limiter := NewRedisLimiter(client)
	for _, policy := range []Policy{Catalog, Submission, Session, Login, Callback, Logout} {
		t.Run(policy.Scope, func(t *testing.T) {
			prefix := "workbench:{" + policy.Scope + "}:"
			keys = append(keys, prefix+"global", prefix+"client:shared")
			for i := 0; i <= policy.PerClient; i++ {
				allowed, err := limiter.Allow(ctx, policy, "shared")
				if err != nil || allowed != (i < policy.PerClient) {
					t.Fatalf("client threshold %d: %v %v", i, allowed, err)
				}
			}
			remaining := policy.Global - policy.PerClient
			count := remaining + 20
			results := make(chan bool, count)
			var wg sync.WaitGroup
			for i := 0; i < count; i++ {
				key := fmt.Sprintf("client-%d", i)
				keys = append(keys, prefix+"client:"+key)
				wg.Add(1)
				go func(key string) {
					defer wg.Done()
					allowed, err := limiter.Allow(ctx, policy, key)
					if err != nil {
						t.Error(err)
					}
					results <- allowed
				}(key)
			}
			wg.Wait()
			close(results)
			accepted := 0
			for allowed := range results {
				if allowed {
					accepted++
				}
			}
			if accepted != remaining {
				t.Fatalf("global threshold: accepted=%d want=%d", accepted, remaining)
			}
			ttl, err := client.TTL(ctx, prefix+"global").Result()
			if err != nil || ttl <= 0 || ttl > time.Minute {
				t.Fatalf("TTL=%s %v", ttl, err)
			}
			if err := client.Del(ctx, prefix+"global", prefix+"client:shared").Err(); err != nil {
				t.Fatal(err)
			}
			if allowed, err := limiter.Allow(ctx, policy, "shared"); err != nil || !allowed {
				t.Fatalf("new window rejected: %v %v", allowed, err)
			}
		})
	}
	for _, user := range []string{"curator-a", "curator-b"} {
		keys = append(keys, "workbench:contributor:"+user)
		for i := 0; i <= ContributorLimit; i++ {
			allowed, err := limiter.AllowContributor(ctx, user)
			if err != nil || allowed != (i < ContributorLimit) {
				t.Fatalf("contributor threshold: %v %v", allowed, err)
			}
		}
	}
}
