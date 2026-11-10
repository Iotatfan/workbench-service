package ratelimit

import (
	"context"
	"errors"

	"github.com/redis/go-redis/v9"
)

type RedisLimiter struct{ client redis.UniversalClient }

func NewRedisLimiter(client redis.UniversalClient) *RedisLimiter {
	return &RedisLimiter{client: client}
}

// The global budget bounds client-key creation; denied requests create no keys.
func (l *RedisLimiter) Allow(ctx context.Context, policy Policy, client string) (bool, error) {
	const script = `
local global = tonumber(redis.call('GET', KEYS[1]) or '0')
if global >= tonumber(ARGV[1]) then return 0 end
local client = tonumber(redis.call('GET', KEYS[2]) or '0')
if client >= tonumber(ARGV[2]) then return 0 end
if redis.call('INCR', KEYS[1]) == 1 then redis.call('EXPIRE', KEYS[1], ARGV[3]) end
if redis.call('INCR', KEYS[2]) == 1 then redis.call('EXPIRE', KEYS[2], ARGV[3]) end
return 1`
	prefix := "workbench:{" + policy.Scope + "}:"
	value, err := l.client.Eval(ctx, script, []string{prefix + "global", prefix + "client:" + client}, policy.Global, policy.PerClient, int(Window.Seconds())).Int()
	if err != nil {
		return false, errors.New("workbench rate limit storage unavailable")
	}
	return value == 1, nil
}
func (l *RedisLimiter) AllowContributor(ctx context.Context, key string) (bool, error) {
	const script = `
local count = tonumber(redis.call('GET', KEYS[1]) or '0')
if count >= tonumber(ARGV[1]) then return 0 end
if redis.call('INCR', KEYS[1]) == 1 then redis.call('EXPIRE', KEYS[1], ARGV[2]) end
return 1`
	value, err := l.client.Eval(ctx, script, []string{"workbench:contributor:" + key}, ContributorLimit, int(Window.Seconds())).Int()
	if err != nil {
		return false, errors.New("workbench rate limit storage unavailable")
	}
	return value == 1, nil
}
