//go:build integration

package auth

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestRedisAuthenticationStore(t *testing.T) {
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
	store := NewRedisStore(client)
	state := "test-random-state"
	token := "test-random-session"
	binding := hash("test-browser-binding")
	keys := []string{"workbench:oauth:" + hash(state), "workbench:session:" + hash(token)}
	for _, key := range keys {
		exists, err := client.Exists(ctx, key).Result()
		if err != nil {
			t.Fatal(err)
		}
		if exists != 0 {
			t.Fatal("test key already exists; use a dedicated test Redis")
		}
	}
	t.Cleanup(func() {
		if err := client.Del(ctx, keys...).Err(); err != nil {
			t.Error(err)
		}
	})
	record := OAuthState{BindingHash: binding, Verifier: "pkce-verifier", ExpiresAt: time.Now().Add(OAuthLifetime)}
	if err := store.PutState(ctx, state, record); err != nil {
		t.Fatal(err)
	}
	ttl, err := client.TTL(ctx, keys[0]).Result()
	if err != nil || ttl <= 0 || ttl > OAuthLifetime {
		t.Fatalf("OAuth TTL: %s %v", ttl, err)
	}
	if _, err := store.ConsumeState(ctx, state, hash("different-browser")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong binding accepted: %v", err)
	}
	results := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := store.ConsumeState(ctx, state, binding); results <- err }()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		} else if !errors.Is(err, ErrNotFound) {
			t.Error(err)
		}
	}
	if accepted != 1 {
		t.Fatalf("state consumed %d times", accepted)
	}
	record.ExpiresAt = time.Now().Add(-time.Minute)
	if err := store.PutState(ctx, state, record); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConsumeState(ctx, state, binding); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired state accepted")
	}
	session := Session{ContributorID: "contributor", GitHubUserID: "42", CSRFToken: "csrf", ExpiresAt: time.Now().Add(SessionLifetime)}
	if err := store.PutSession(ctx, token, session); err != nil {
		t.Fatal(err)
	}
	stored, err := store.LoadSession(ctx, token)
	if err != nil || stored.ContributorID != "contributor" {
		t.Fatalf("session: %+v %v", stored, err)
	}
	ttl, err = client.TTL(ctx, keys[1]).Result()
	if err != nil || ttl <= 0 || ttl > SessionLifetime {
		t.Fatalf("session TTL: %s %v", ttl, err)
	}
	if _, err := store.LoadSession(ctx, token); err != nil {
		t.Fatal(err)
	}
	after, err := client.TTL(ctx, keys[1]).Result()
	if err != nil || after > ttl {
		t.Fatal("session lifetime renewed")
	}
	if err := store.DeleteSession(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadSession(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted session accepted")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadSession(ctx, token); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatal("Redis outage became missing-session success")
	}
	client = redis.NewClient(&redis.Options{Addr: address})
}
