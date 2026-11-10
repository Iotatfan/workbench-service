package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	OAuthLifetime   = 10 * time.Minute
	SessionLifetime = 8 * time.Hour
)

var ErrNotFound = errors.New("authentication record not found")
var ErrProvider = errors.New("github authentication failed")

type OAuthState struct {
	BindingHash string    `json:"bindingHash"`
	Verifier    string    `json:"verifier"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

type Session struct {
	ContributorID string    `json:"contributorId"`
	GitHubUserID  string    `json:"githubUserId"`
	GitHubLogin   string    `json:"githubLogin"`
	CSRFToken     string    `json:"csrfToken"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type Store interface {
	PutState(context.Context, string, OAuthState) error
	ConsumeState(context.Context, string, string) (OAuthState, error)
	PutSession(context.Context, string, Session) error
	LoadSession(context.Context, string) (Session, error)
	DeleteSession(context.Context, string) error
}

func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

type RedisStore struct{ client redis.UniversalClient }

func NewRedisStore(client redis.UniversalClient) *RedisStore { return &RedisStore{client: client} }

func (s *RedisStore) put(ctx context.Context, key string, value any, ttl time.Duration) error {
	body, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode authentication record: %w", err)
	}
	if err := s.client.Set(ctx, key, body, ttl).Err(); err != nil {
		return errors.New("authentication storage unavailable")
	}
	return nil
}
func (s *RedisStore) PutState(ctx context.Context, state string, record OAuthState) error {
	return s.put(ctx, "workbench:oauth:"+hash(state), record, OAuthLifetime)
}
func (s *RedisStore) ConsumeState(ctx context.Context, state, bindingHash string) (OAuthState, error) {
	const script = `
local record = redis.call('GET', KEYS[1])
if not record then return false end
local decoded = cjson.decode(record)
if decoded.bindingHash ~= ARGV[1] then return false end
redis.call('DEL', KEYS[1])
return record`
	body, err := s.client.Eval(ctx, script, []string{"workbench:oauth:" + hash(state)}, bindingHash).Text()
	if errors.Is(err, redis.Nil) {
		return OAuthState{}, ErrNotFound
	}
	if err != nil {
		return OAuthState{}, errors.New("authentication storage unavailable")
	}
	var record OAuthState
	if err := json.Unmarshal([]byte(body), &record); err != nil {
		return OAuthState{}, errors.New("invalid authentication record")
	}
	if !record.ExpiresAt.After(time.Now()) || record.Verifier == "" {
		return OAuthState{}, ErrNotFound
	}
	return record, nil
}
func (s *RedisStore) PutSession(ctx context.Context, token string, record Session) error {
	ttl := time.Until(record.ExpiresAt)
	if ttl <= 0 {
		return ErrNotFound
	}
	return s.put(ctx, "workbench:session:"+hash(token), record, ttl)
}
func (s *RedisStore) LoadSession(ctx context.Context, token string) (Session, error) {
	body, err := s.client.Get(ctx, "workbench:session:"+hash(token)).Bytes()
	if errors.Is(err, redis.Nil) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, errors.New("authentication storage unavailable")
	}
	var record Session
	if err := json.Unmarshal(body, &record); err != nil {
		return Session{}, errors.New("invalid session record")
	}
	if !record.ExpiresAt.After(time.Now()) || record.ContributorID == "" || record.GitHubUserID == "" || record.CSRFToken == "" {
		return Session{}, ErrNotFound
	}
	return record, nil
}
func (s *RedisStore) DeleteSession(ctx context.Context, token string) error {
	if err := s.client.Del(ctx, "workbench:session:"+hash(token)).Err(); err != nil {
		return errors.New("authentication storage unavailable")
	}
	return nil
}
