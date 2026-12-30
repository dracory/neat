package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	defaultRedisPrefix = "neat:query-cache"
	redisPruneInterval = 64
	redisPruneSample   = 16
)

// redisSetScript validates dependency generations and atomically replaces an
// entry and its tag memberships. The payload and current tag identity live in
// one Redis hash so eviction cannot remove one without the other. The tag
// identity is JSON-encoded because application tags are arbitrary strings. Tag indexes
// are sorted sets whose positive scores are expiry times in milliseconds; -1
// means no expiry.
var redisSetScript = redis.NewScript(`
local entry_key = KEYS[1]
local registry_key = KEYS[2]
local value = ARGV[1]
local ttl_ms = tonumber(ARGV[2])
local tag_count = tonumber(ARGV[3])
local generation_count = tonumber(ARGV[4])
local tag_blob = ARGV[5]

local function split_tags(blob)
	if blob == false or blob == nil or blob == '' then
		return {}
	end
	local ok, result = pcall(cjson.decode, blob)
	if ok and type(result) == 'table' then
		return result
	end
	return {}
end

local function unregister_if_empty(tag_key)
	if redis.call('ZCARD', tag_key) == 0 then
		redis.call('SREM', registry_key, tag_key)
	end
end

for i = 1, generation_count do
	local generation_key = KEYS[2 + tag_count + i]
	local expected = ARGV[5 + i]
	local actual = redis.call('GET', generation_key) or '0'
	if actual ~= expected then
		return 0
	end
end

local time_parts = redis.call('TIME')
local now_ms = (tonumber(time_parts[1]) * 1000) + math.floor(tonumber(time_parts[2]) / 1000)
local expires_at_ms = -1
if ttl_ms > 0 then
	expires_at_ms = now_ms + ttl_ms
end

for _, old_tag_key in ipairs(split_tags(redis.call('HGET', entry_key, 'tags'))) do
	redis.call('ZREM', old_tag_key, entry_key)
	unregister_if_empty(old_tag_key)
end
redis.call('DEL', entry_key)
redis.call('HSET', entry_key, 'payload', value, 'tags', tag_blob)
if ttl_ms > 0 then
	redis.call('PEXPIRE', entry_key, ttl_ms)
end

for i = 1, tag_count do
	local tag_key = KEYS[2 + i]
	redis.call('ZREMRANGEBYSCORE', tag_key, 0, now_ms)
	redis.call('ZADD', tag_key, expires_at_ms, entry_key)
	redis.call('SADD', registry_key, tag_key)
end
return 1
`)

var redisDeleteScript = redis.NewScript(`
local entry_key = KEYS[1]
local registry_key = KEYS[2]
local global_generation_key = KEYS[3]

local function split_tags(blob)
	if blob == false or blob == nil or blob == '' then
		return {}
	end
	local ok, result = pcall(cjson.decode, blob)
	if ok and type(result) == 'table' then
		return result
	end
	return {}
end

redis.call('INCR', global_generation_key)
for _, tag_key in ipairs(split_tags(redis.call('HGET', entry_key, 'tags'))) do
	redis.call('ZREM', tag_key, entry_key)
	if redis.call('ZCARD', tag_key) == 0 then
		redis.call('SREM', registry_key, tag_key)
	end
end
redis.call('DEL', entry_key)
return 1
`)

var redisInvalidateTagScript = redis.NewScript(`
local tag_key = KEYS[1]
local tag_generation_key = KEYS[2]
local global_generation_key = KEYS[3]
local registry_key = KEYS[4]

local function split_tags(blob)
	if blob == false or blob == nil or blob == '' then
		return {}
	end
	local ok, result = pcall(cjson.decode, blob)
	if ok and type(result) == 'table' then
		return result
	end
	return {}
end

local function unregister_if_empty(index_key)
	if redis.call('ZCARD', index_key) == 0 then
		redis.call('SREM', registry_key, index_key)
	end
end

redis.call('INCR', tag_generation_key)
redis.call('INCR', global_generation_key)

local time_parts = redis.call('TIME')
local now_ms = (tonumber(time_parts[1]) * 1000) + math.floor(tonumber(time_parts[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', tag_key, 0, now_ms)

local entries = redis.call('ZRANGE', tag_key, 0, -1)
for _, entry_key in ipairs(entries) do
	local entry_tags = split_tags(redis.call('HGET', entry_key, 'tags'))
	local belongs = false
	for _, member_tag_key in ipairs(entry_tags) do
		if member_tag_key == tag_key then
			belongs = true
			break
		end
	end
	if belongs then
		for _, other_tag_key in ipairs(entry_tags) do
			redis.call('ZREM', other_tag_key, entry_key)
			unregister_if_empty(other_tag_key)
		end
		redis.call('DEL', entry_key)
	end
	redis.call('ZREM', tag_key, entry_key)
end
unregister_if_empty(tag_key)
return #entries
`)

var redisPruneTagScript = redis.NewScript(`
local tag_key = KEYS[1]
local registry_key = KEYS[2]
local now_ms = ARGV[1]
redis.call('ZREMRANGEBYSCORE', tag_key, 0, now_ms)
if redis.call('ZCARD', tag_key) == 0 then
	redis.call('SREM', registry_key, tag_key)
	return 0
end
return redis.call('ZCARD', tag_key)
`)

// Redis stores query cache entries in Redis. It is safe for concurrent use and
// uses Redis hash tags so its atomic scripts also work with cluster clients.
type Redis struct {
	client    redis.UniversalClient
	prefix    string
	operation atomic.Uint64
}

// NewRedis returns a Redis-backed cache. The optional prefix isolates entries
// when the Redis database is shared with other applications.
func NewRedis(client redis.UniversalClient, prefix ...string) *Redis {
	p := defaultRedisPrefix
	if len(prefix) > 0 && strings.TrimSpace(prefix[0]) != "" {
		p = strings.Trim(prefix[0], "{}:")
	}
	if p == "" {
		p = defaultRedisPrefix
	}
	return &Redis{client: client, prefix: p}
}

func (r *Redis) Get(ctx context.Context, key string) ([]byte, bool, error) {
	defer r.maybePruneExpiredTags(ctx)
	value, err := r.client.HGet(ctx, r.entryKey(key), "payload").Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return value, true, nil
}

func (r *Redis) Set(ctx context.Context, key string, value []byte, ttl time.Duration, tags []string) error {
	_, err := r.set(ctx, key, value, ttl, tags, nil)
	return err
}

// SetIfGenerations atomically publishes an entry only when every dependency
// generation still matches expected.
func (r *Redis) SetIfGenerations(ctx context.Context, key string, value []byte, ttl time.Duration, tags []string, expected map[string]uint64) (bool, error) {
	return r.set(ctx, key, value, ttl, tags, expected)
}

func (r *Redis) set(ctx context.Context, key string, value []byte, ttl time.Duration, tags []string, expected map[string]uint64) (bool, error) {
	defer r.maybePruneExpiredTags(ctx)
	entryKey := r.entryKey(key)
	tagKeys := deduplicatedRedisTagKeys(r, tags)
	keys := []string{entryKey, r.registryKey()}
	keys = append(keys, tagKeys...)

	generationTags := make([]string, 0, len(expected))
	for tag := range expected {
		generationTags = append(generationTags, tag)
	}
	for _, tag := range generationTags {
		keys = append(keys, r.generationKey(tag))
	}

	ttlMS := int64(0)
	if ttl > 0 {
		ttlMS = int64((ttl + time.Millisecond - 1) / time.Millisecond)
	}
	tagBlob, err := json.Marshal(tagKeys)
	if err != nil {
		return false, err
	}
	args := []any{value, ttlMS, len(tagKeys), len(generationTags), string(tagBlob)}
	for _, tag := range generationTags {
		args = append(args, strconv.FormatUint(expected[tag], 10))
	}
	result, err := redisSetScript.Run(ctx, r.client, keys, args...).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

func (r *Redis) Delete(ctx context.Context, key string) error {
	defer r.maybePruneExpiredTags(ctx)
	return redisDeleteScript.Run(ctx, r.client, []string{r.entryKey(key), r.registryKey(), r.generationKey(GlobalGenerationTag)}).Err()
}

func (r *Redis) InvalidateTags(ctx context.Context, tags ...string) error {
	defer r.maybePruneExpiredTags(ctx)
	for _, tag := range tags {
		if tag == "" {
			continue
		}
		keys := []string{r.tagKey(tag), r.generationKey(tag), r.generationKey(GlobalGenerationTag), r.registryKey()}
		if err := redisInvalidateTagScript.Run(ctx, r.client, keys).Err(); err != nil {
			return err
		}
	}
	return nil
}

// Generations returns the current generation for each dependency tag. Tags that
// have never been invalidated have generation zero.
func (r *Redis) Generations(ctx context.Context, tags ...string) (map[string]uint64, error) {
	defer r.maybePruneExpiredTags(ctx)
	unique := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		if tag == "" {
			continue
		}
		if _, ok := seen[tag]; !ok {
			seen[tag] = struct{}{}
			unique = append(unique, tag)
		}
	}
	result := make(map[string]uint64, len(unique))
	if len(unique) == 0 {
		return result, nil
	}
	keys := make([]string, len(unique))
	for i, tag := range unique {
		keys[i] = r.generationKey(tag)
	}
	values, err := r.client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	for i, tag := range unique {
		if values[i] == nil {
			result[tag] = 0
			continue
		}
		text, ok := values[i].(string)
		if !ok {
			return nil, fmt.Errorf("unexpected Redis generation type %T", values[i])
		}
		generation, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid Redis generation for tag: %w", err)
		}
		result[tag] = generation
	}
	return result, nil
}

func (r *Redis) maybePruneExpiredTags(ctx context.Context) {
	if r.operation.Add(1)%redisPruneInterval != 0 {
		return
	}
	tagKeys, err := r.client.SRandMemberN(ctx, r.registryKey(), redisPruneSample).Result()
	if err != nil || len(tagKeys) == 0 {
		return
	}
	serverTime, err := r.client.Time(ctx).Result()
	if err != nil {
		return
	}
	now := strconv.FormatInt(serverTime.UnixMilli(), 10)
	pipe := r.client.Pipeline()
	for _, tagKey := range tagKeys {
		redisPruneTagScript.Eval(ctx, pipe, []string{tagKey, r.registryKey()}, now)
	}
	_, _ = pipe.Exec(ctx)
}

func deduplicatedRedisTagKeys(r *Redis, tags []string) []string {
	keys := make([]string, 0, len(tags))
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
	return keys
}

func (r *Redis) namespace() string {
	return "{" + r.prefix + "}"
}

func (r *Redis) entryPrefix() string {
	return r.namespace() + ":entry:"
}

func (r *Redis) entryKey(key string) string {
	return r.entryPrefix() + key
}

func (r *Redis) registryKey() string {
	return r.namespace() + ":tag-registry"
}

func hashRedisPart(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (r *Redis) tagKey(tag string) string {
	return r.namespace() + ":tag:" + hashRedisPart(tag)
}

func (r *Redis) generationKey(tag string) string {
	return r.namespace() + ":generation:" + hashRedisPart(tag)
}
