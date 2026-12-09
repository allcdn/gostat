package hotstats

import "github.com/redis/go-redis/v9"

// 热路径在一个 Lua 调用内完成去重、计数、会话和 HLL 更新，避免多轮网络往返。
var applyPageView = redis.NewScript(`
if redis.call('EXISTS', KEYS[#KEYS]) == 1 then
  return 0
end
if redis.call('SET', KEYS[1], '1', 'EX', ARGV[1], 'NX') == false then
  return 0
end
local detail_ttl = tonumber(ARGV[2])
local session_ttl = tonumber(ARGV[3])
local visitor = ARGV[4]
local ip_hash = ARGV[5]
local page_view_id = ARGV[6]
local session_key = ARGV[7]
local at = ARGV[8]
local day = ARGV[9]
local hour = ARGV[10]
local site_id = ARGV[11]
local path = ARGV[12]
local host = ARGV[13]
local source_type = ARGV[14]
local source_domain = ARGV[15]
local device = ARGV[16]
local os = ARGV[17]
local browser = ARGV[18]
local title = ARGV[19]
local dimension_count = tonumber(ARGV[20])
local dirty_score = ARGV[21]
local ip_address = ARGV[22]
local user_agent = ARGV[23]
local country = ARGV[24]
local region = ARGV[25]
local city = ARGV[26]
local isp = ARGV[27]
local search_keyword = ARGV[28]
local search_engine = ARGV[29]

local created_day = redis.call('EXISTS', KEYS[2]) == 0
local created_hour = redis.call('EXISTS', KEYS[3]) == 0
redis.call('HINCRBY', KEYS[2], 'pv', 1)
redis.call('HSET', KEYS[2], 'site_id', site_id, 'bucket_date', day, 'updated_at', at)
redis.call('HINCRBY', KEYS[3], 'pv', 1)
redis.call('HSET', KEYS[3], 'site_id', site_id, 'bucket_hour', hour, 'updated_at', at)
redis.call('EXPIRE', KEYS[2], detail_ttl)
redis.call('EXPIRE', KEYS[3], detail_ttl)

redis.call('PFADD', KEYS[4], visitor)
redis.call('PFADD', KEYS[5], ip_hash)
redis.call('PFADD', KEYS[6], visitor)
redis.call('PFADD', KEYS[7], ip_hash)
redis.call('HINCRBY', KEYS[16], 'pv', 1)
redis.call('HSET', KEYS[16], 'site_id', site_id, 'minute', at, 'updated_at', at)
redis.call('PFADD', KEYS[17], visitor)
redis.call('PFADD', KEYS[18], ip_hash)
redis.call('EXPIRE', KEYS[16], 7200)
redis.call('EXPIRE', KEYS[17], 7200)
redis.call('EXPIRE', KEYS[18], 7200)
redis.call('EXPIRE', KEYS[4], detail_ttl)
redis.call('EXPIRE', KEYS[5], detail_ttl)
redis.call('EXPIRE', KEYS[6], detail_ttl)
redis.call('EXPIRE', KEYS[7], detail_ttl)

if redis.call('EXISTS', KEYS[13]) == 0 then
  redis.call('HSET', KEYS[13], 'visitors', redis.call('PFCOUNT', KEYS[8]), 'captured_at', at)
  redis.call('EXPIRE', KEYS[13], detail_ttl)
end
redis.call('PFADD', KEYS[8], visitor)

redis.call('HSETNX', KEYS[9], 'first_seen', at)
redis.call('HSET', KEYS[9], 'last_seen', at, 'visitor_key', visitor, 'site_id', site_id)
redis.call('EXPIRE', KEYS[9], detail_ttl)
local visitor_first_seen = redis.call('HGET', KEYS[9], 'first_seen')

local new_visit = redis.call('SET', KEYS[14], '1', 'EX', session_ttl, 'NX')
if new_visit then
  redis.call('HINCRBY', KEYS[2], 'visits', 1)
  redis.call('HINCRBY', KEYS[3], 'visits', 1)
  redis.call('HINCRBY', KEYS[16], 'visits', 1)
end
redis.call('HSETNX', KEYS[10], 'started_at', at)
redis.call('HSET', KEYS[10], 'site_id', site_id, 'visitor_key', visitor, 'session_key', session_key,
  'visitor_first_seen_at', visitor_first_seen,
  'last_seen_at', at, 'entry_path', path, 'host', host, 'source_type', source_type,
  'source_domain', source_domain, 'device', device, 'os', os, 'browser', browser,
  'last_page_view_id', page_view_id, 'ip_address', ip_address, 'user_agent', user_agent,
  'country', country, 'region', region, 'city', city, 'isp', isp)
redis.call('HSET', KEYS[10], 'search_keyword', search_keyword, 'search_engine', search_engine)
redis.call('HINCRBY', KEYS[10], 'page_views', 1)
redis.call('EXPIRE', KEYS[10], detail_ttl)
redis.call('ZADD', KEYS[15], dirty_score, session_key)
redis.call('EXPIRE', KEYS[15], detail_ttl)
redis.call('RPUSH', KEYS[21], path)
redis.call('LTRIM', KEYS[21], -100, -1)
redis.call('EXPIRE', KEYS[21], detail_ttl)

redis.call('HINCRBY', KEYS[19], 'pv', 1)
redis.call('HSET', KEYS[19], 'site_id', site_id, 'ip_address', ip_address, 'country', country,
  'region', region, 'city', city, 'isp', isp, 'updated_at', at)
if new_visit then
  redis.call('HINCRBY', KEYS[19], 'visits', 1)
end
redis.call('PFADD', KEYS[20], visitor)
redis.call('EXPIRE', KEYS[19], detail_ttl)
redis.call('EXPIRE', KEYS[20], detail_ttl)

redis.call('SADD', KEYS[11], KEYS[2], KEYS[3], KEYS[4], KEYS[5], KEYS[6], KEYS[7], KEYS[8], KEYS[19], KEYS[20])
redis.call('ZADD', KEYS[12], 'NX', dirty_score, KEYS[11])
if dimension_count > 0 then
  for index = 0, dimension_count - 1 do
    local key_offset = 22 + index * 3
    local arg_offset = 30 + index * 5
    local dimension_key = KEYS[key_offset]
    local uv_key = KEYS[key_offset + 1]
    local ip_key = KEYS[key_offset + 2]
    local dimension = ARGV[arg_offset]
    local dimension_hash = ARGV[arg_offset + 1]
    local dimension_value = ARGV[arg_offset + 2]
    local label = ARGV[arg_offset + 3]
    local only_new_visit = ARGV[arg_offset + 4]
    if not dimension_key or not uv_key or not ip_key or not dimension or not dimension_hash or
      not dimension_value or not label then
      return redis.error_reply('missing hotstats dimension fields at '..tostring(index))
    end
    if only_new_visit ~= '1' or new_visit then
      redis.call('HINCRBY', dimension_key, 'pv', 1)
      redis.call('HSET', dimension_key, 'site_id', site_id, 'bucket_date', day,
        'dimension', dimension, 'dimension_hash', dimension_hash,
        'dimension_key', dimension_value, 'label', label, 'updated_at', at)
      if new_visit then
        redis.call('HINCRBY', dimension_key, 'visits', 1)
      end
      redis.call('PFADD', uv_key, visitor)
      redis.call('PFADD', ip_key, ip_hash)
      redis.call('EXPIRE', dimension_key, detail_ttl)
      redis.call('EXPIRE', uv_key, detail_ttl)
      redis.call('EXPIRE', ip_key, detail_ttl)
      redis.call('SADD', KEYS[11], dimension_key, uv_key, ip_key)
    end
  end
end
if created_day or created_hour then
  redis.call('EXPIRE', KEYS[11], 2592000)
  redis.call('EXPIRE', KEYS[12], 2592000)
end
return 1
`)

var applyPageLeave = redis.NewScript(`
if redis.call('EXISTS', KEYS[#KEYS]) == 1 then
  return 0
end
if redis.call('SET', KEYS[1], '1', 'EX', ARGV[1], 'NX') == false then
  return 0
end
local detail_ttl = tonumber(ARGV[2])
local site_id = ARGV[3]
local session_key = ARGV[4]
local at = ARGV[5]
local duration = tonumber(ARGV[6])
local scroll = tonumber(ARGV[7])
local dirty_score = ARGV[8]

redis.call('HINCRBY', KEYS[2], 'sessions_closed', 1)
redis.call('HINCRBY', KEYS[2], 'duration_ms', duration)
redis.call('HINCRBY', KEYS[2], 'scroll_depth', scroll)
redis.call('HSET', KEYS[2], 'updated_at', at, 'site_id', site_id)
redis.call('EXPIRE', KEYS[2], detail_ttl)
redis.call('HINCRBY', KEYS[3], 'sessions_closed', 1)
redis.call('HINCRBY', KEYS[3], 'duration_ms', duration)
redis.call('HINCRBY', KEYS[3], 'scroll_depth', scroll)
redis.call('HSET', KEYS[3], 'updated_at', at, 'site_id', site_id)
redis.call('EXPIRE', KEYS[3], detail_ttl)

redis.call('HSETNX', KEYS[4], 'site_id', site_id)
redis.call('HSET', KEYS[4], 'ended_at', at, 'duration_ms', duration, 'scroll_depth', scroll,
  'last_seen_at', at, 'session_key', session_key)
redis.call('EXPIRE', KEYS[4], detail_ttl)
redis.call('SADD', KEYS[5], KEYS[2], KEYS[3])
redis.call('ZADD', KEYS[6], 'NX', dirty_score, KEYS[5])
redis.call('EXPIRE', KEYS[5], 2592000)
return 1
`)

var applySpiderEvent = redis.NewScript(`
if redis.call('EXISTS', KEYS[#KEYS]) == 1 then
  return 0
end
if redis.call('SET', KEYS[1], '1', 'EX', ARGV[1], 'NX') == false then
  return 0
end
local detail_ttl = tonumber(ARGV[2])
local site_id = ARGV[3]
local browser = ARGV[4]
local browser_hash = ARGV[5]
local day = ARGV[6]
local path_hash = ARGV[7]
local ip_hash = ARGV[8]
local at = ARGV[9]
local score = ARGV[10]
redis.call('HINCRBY', KEYS[2], 'crawls', 1)
redis.call('HSET', KEYS[2], 'site_id', site_id, 'bucket_date', day, 'browser', browser,
  'browser_hash', browser_hash, 'last_at', at)
redis.call('HSETNX', KEYS[2], 'first_at', at)
redis.call('PFADD', KEYS[3], path_hash)
redis.call('PFADD', KEYS[4], ip_hash)
redis.call('EXPIRE', KEYS[2], detail_ttl)
redis.call('EXPIRE', KEYS[3], detail_ttl)
redis.call('EXPIRE', KEYS[4], detail_ttl)
redis.call('SADD', KEYS[5], KEYS[2])
redis.call('SADD', KEYS[6], KEYS[2], KEYS[3], KEYS[4])
redis.call('ZADD', KEYS[7], 'NX', score, KEYS[6])
redis.call('EXPIRE', KEYS[5], detail_ttl)
redis.call('EXPIRE', KEYS[6], 604800)
redis.call('EXPIRE', KEYS[7], 604800)
return 1
`)
