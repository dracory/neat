package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const defaultRedisPrefix = "neat:query-cache"

var redisSetScript = redis.NewScript(`
local entry_key = KEYS[1]
local entry_tags_key = KEYS[2]
local value = ARGV[1]
local ttl_ms = tonumber(ARGV[2])

for _, tag_key in ipairs(redis.call('SMEMBERS', entry_tags_key)) do
	redis.call('SREM', tag_key, entry_key)
end
redis.call('DEL', entry_tags_key)

if ttl_ms > 0 then
	redis.call('SET', entry_key, value, 'PX', ttl_ms)
else
	redis.call('SET', entry_key, value)
end

for i = 3, #KEYS do
	redis.call('SADD', KEYS[i], entry_key)
	redis.call('SADD', entry_tags_key, KEYS[i])
end
if ttl_ms > 0 then
	redis.call('PEXPIRE', entry_tags_key, ttl_ms)
end
return 1
`)

var redisDeleteScript = redis.NewScript(`
local entry_key = KEYS[1]
local entry_tags_key = KEYS[2]
for _, tag_key in ipairs(redis.call('SMEMBERS', entry_tags_key)) do
	redis.call('SREM', tag_key, entry_key)
end
redis.call('DEL', entry_tags_key, entry_key)
return 1
`)

var redisInvalidateTagScript = redis.NewScript(`
local tag_key = KEYS[1]
local entry_prefix = ARGV[1]
local entry_tags_prefix = ARGV[2]
local entries = redis.call('SMEMBERS', tag_key)
for _, entry_key in ipairs(entries) do
	local suffix = string.sub(entry_key, string.len(entry_prefix) + 1)
	local entry_tags_key = entry_tags_prefix .. suffix
	for _, other_tag_key in ipairs(redis.call('SMEMBERS', entry_tags_key)) do
		redis.call('SREM', other_tag_key, entry_key)
	end
	redis.call('DEL', entry_tags_key, entry_key)
end
redis.call('DEL', tag_key)
return #entries
`)

// Redis stores query cache entries in Redis. It is safe for concurrent use and
// uses Redis hash tags so its atomic scripts also work with cluster clients.
type Redis struct {
	client redis.UniversalClient
	prefix string
}

// NewRedis returns a Redis-backed cache. The optional prefix isolates entries
// when the Redis database is shared with other applications.
func NewRedis(client redis.UniversalClient, prefix ...string) *Redis {
	p := defaultRedisPrefix
	if len(prefix) > 0 && strings.TrimSpace(prefix[0]) != "" {
		p = strings.Trim(prefix[0], "{}:")
	}
	return &Redis{client: client, prefix: p}
}

func (r *Redis) Get(ctx context.Context, key string) ([]byte, bool, error) {
	value, err := r.client.Get(ctx, r.entryKey(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return value, true, nil
}

func (r *Redis) Set(ctx context.Context, key string, value []byte, ttl time.Duration, tags []string) error {
	entryKey := r.entryKey(key)
	keys := []string{entryKey, r.entryTagsKey(key)}
	seen := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		if tag == "" {
			continue
		}
		tagKey := r.tagKey(tag)
		if _, ok := seen[tagKey]; ok {
			continue
		}
		seen[tagKey] = struct{}{}
		keys = append(keys, tagKey)
	}
	ttlMS := int64(0)
	if ttl > 0 {
		ttlMS = int64((ttl + time.Millisecond - 1) / time.Millisecond)
	}
	return redisSetScript.Run(ctx, r.client, keys, value, ttlMS).Err()
}

func (r *Redis) Delete(ctx context.Context, key string) error {
	return redisDeleteScript.Run(ctx, r.client, []string{r.entryKey(key), r.entryTagsKey(key)}).Err()
}

func (r *Redis) InvalidateTags(ctx context.Context, tags ...string) error {
	for _, tag := range tags {
		if tag == "" {
			continue
		}
		if err := redisInvalidateTagScript.Run(ctx, r.client, []string{r.tagKey(tag)}, r.entryPrefix(), r.entryTagsPrefix()).Err(); err != nil {
			return err
		}
	}
	return nil
}

func (r *Redis) namespace() string {
	return "{" + r.prefix + "}"
}

func (r *Redis) entryPrefix() string {
	return r.namespace() + ":entry:"
}

func (r *Redis) entryTagsPrefix() string {
	return r.namespace() + ":entry-tags:"
}

func (r *Redis) entryKey(key string) string {
	return r.entryPrefix() + key
}

func (r *Redis) entryTagsKey(key string) string {
	return r.entryTagsPrefix() + key
}

func (r *Redis) tagKey(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return r.namespace() + ":tag:" + hex.EncodeToString(sum[:])
}
