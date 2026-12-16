package hotstats

import "github.com/redis/go-redis/v9"

// 旧代次可以确认丢弃；目录缺失或落后时必须保留重试机会。
const siteGuard = `
local function site_status(epoch_key)
  if redis.call('EXISTS', KEYS[#KEYS]) == 1 then return 0 end
  local expected = ARGV[#ARGV]
  if expected == '' then return nil end
  local current = redis.call('GET', epoch_key)
  if current == expected then return nil end
  if current and (string.sub(current, 1, 9) == 'clearing:' or #current > #expected or (#current == #expected and current > expected)) then return 0 end
  return redis.error_reply('SITEUNAVAILABLE site generation not ready')
end
`

// Redis Lua 遇错不会回滚之前的写入。写计数前检查键的结构，避免重试重复累加。
const validateHotKeys = `
local function check_type(key, expected)
  local kind = redis.call('TYPE', key).ok
  if kind ~= 'none' and kind ~= expected then error('invalid hot key type') end
end
local function check_hll(key)
  local header = redis.call('GETRANGE', key, 0, 15)
  if header == '' and redis.call('EXISTS', key) == 0 then return end
  local encoding = string.byte(header, 5)
  if #header ~= 16 or string.sub(header, 1, 4) ~= 'HYLL' or encoding > 1 or
     (encoding == 0 and redis.call('STRLEN', key) ~= 12304) then error('invalid hot HLL') end
end
`

// 热路径在一个 Lua 调用内完成去重、计数、会话和 HLL 更新，避免多轮网络往返。
var applyPageView = redis.NewScript(siteGuard + validateHotKeys + `
local status = site_status(KEYS[#KEYS - 2])
if status then return status end
local page_owner = KEYS[#KEYS - 1]
if redis.call('EXISTS', KEYS[1], page_owner) ~= 0 then
  return 0
end
local aggregate_ttl = tonumber(ARGV[2])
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
local extra_offset = 30 + tonumber(ARGV[20]) * 5
local source_path = ARGV[extra_offset]
local event_ms = tonumber(ARGV[extra_offset + 1])
local client_visitor_first = ARGV[extra_offset + 2]
local session_detail_ttl = tonumber(ARGV[extra_offset + 3])
local hour_ttl = tonumber(ARGV[extra_offset + 4])
local day_start = ARGV[extra_offset + 5]
local search_index = KEYS[22 + tonumber(ARGV[20]) * 3]
local function start_bucket(key, bucket)
  if not bucket then return key end
  return string.match(key, '^(.*:)') .. bucket
end
local function prepare_card_bucket(key)
  if redis.call('EXISTS', key) == 0 then return false end
  if redis.call('HEXISTS', key, 'card_complete') == 0 then
    redis.call('HSET', key, 'card_complete', '0')
    redis.call('HINCRBY', key, 'card_revision', 1)
  end
  return true
end
local function mark_card_incomplete(key)
  if redis.call('EXISTS', key) == 0 then return end
  if redis.call('HGET', key, 'card_complete') ~= '0' then
    redis.call('HSET', key, 'card_complete', '0')
    redis.call('HINCRBY', key, 'card_revision', 1)
  end
end

for _, i in ipairs({2, 3, 10, 16, 19}) do check_type(KEYS[i], 'hash') end
for _, i in ipairs({4, 5, 6, 7, 8, 17, 18, 20}) do check_hll(KEYS[i]) end
check_type(KEYS[9], 'string')
check_type(KEYS[13], 'string')
check_type(KEYS[11], 'set')
check_type(KEYS[12], 'zset')
check_type(KEYS[15], 'zset')
check_type(KEYS[21], 'list')
if search_keyword ~= '' then check_type(search_index, 'zset') end
for i = 0, dimension_count - 1 do
  local offset = 22 + i * 3
  check_type(KEYS[offset], 'hash')
  check_hll(KEYS[offset + 1])
  check_hll(KEYS[offset + 2])
end

local day_card_new = redis.call('EXISTS', KEYS[2]) == 0
local hour_card_new = redis.call('EXISTS', KEYS[3]) == 0
redis.call('HINCRBY', KEYS[2], 'pv', 1)
redis.call('HSET', KEYS[2], 'site_id', site_id, 'bucket_date', day, 'updated_at', at)
if day_card_new then
  redis.call('HSET', KEYS[2], 'card_complete', '1', 'card_sessions', 0,
    'card_multi_sessions', 0, 'card_closed', 0, 'card_duration_ms', 0, 'card_revision', 0)
end
redis.call('HINCRBY', KEYS[3], 'pv', 1)
redis.call('HSET', KEYS[3], 'site_id', site_id, 'bucket_hour', hour, 'updated_at', at)
if hour_card_new then
  redis.call('HSET', KEYS[3], 'card_complete', '1', 'card_sessions', 0,
    'card_multi_sessions', 0, 'card_closed', 0, 'card_duration_ms', 0, 'card_revision', 0)
end
redis.call('EXPIRE', KEYS[2], aggregate_ttl)
redis.call('EXPIRE', KEYS[3], hour_ttl)

redis.call('PFADD', KEYS[4], visitor)
redis.call('PFADD', KEYS[5], ip_hash)
redis.call('PFADD', KEYS[6], visitor)
redis.call('PFADD', KEYS[7], ip_hash)
redis.call('HINCRBY', KEYS[16], 'pv', 1)
redis.call('HSET', KEYS[16], 'site_id', site_id, 'minute', at, 'updated_at', at)
redis.call('PFADD', KEYS[17], visitor)
redis.call('PFADD', KEYS[18], ip_hash)
redis.call('EXPIRE', KEYS[16], 3600)
redis.call('EXPIRE', KEYS[17], 3600)
redis.call('EXPIRE', KEYS[18], 3600)
redis.call('EXPIRE', KEYS[4], aggregate_ttl)
redis.call('EXPIRE', KEYS[5], aggregate_ttl)
redis.call('EXPIRE', KEYS[6], hour_ttl)
redis.call('EXPIRE', KEYS[7], hour_ttl)

redis.call('PFADD', KEYS[8], visitor)
redis.call('EXPIRE', KEYS[8], 2592000)

local visitor_first_seen = redis.call('GET', KEYS[9])
local first_confirmed = visitor_first_seen and redis.call('GET', KEYS[13]) == visitor_first_seen
if not visitor_first_seen then
  local initial_first = at
  if client_visitor_first ~= '' then
    initial_first = client_visitor_first
  end
  redis.call('SET', KEYS[9], initial_first, 'EX', session_detail_ttl)
  visitor_first_seen = initial_first
else
  -- 此前只有服务端观察上界；客户端补充更早的创建时间时，保留两者中更早的事实。
  if not first_confirmed and client_visitor_first ~= '' and client_visitor_first < visitor_first_seen then
    visitor_first_seen = client_visitor_first
    redis.call('SET', KEYS[9], visitor_first_seen)
  end
  redis.call('EXPIRE', KEYS[9], session_detail_ttl)
end
if client_visitor_first ~= '' then
  first_confirmed = true
  redis.call('SET', KEYS[13], visitor_first_seen, 'EX', session_detail_ttl)
elseif first_confirmed then
  redis.call('EXPIRE', KEYS[13], session_detail_ttl)
end
-- 首次事实早于站点午夜即可证实回访。没有客户端首次时间时，本次观察不能证明从未来过。
local cohort = ''
if string.sub(visitor_first_seen,1,19) < string.sub(day_start,1,19) then
  cohort = 'old'
elseif first_confirmed and string.sub(visitor_first_seen,1,19) <= string.sub(at,1,19) then
  cohort = 'new'
end
if cohort ~= '' then redis.call('HINCRBY', KEYS[2], 'cohort_pv', 1) end

local new_session = redis.call('EXISTS', KEYS[10]) == 0
local marker_added = redis.call('SET', KEYS[14], '1', 'EX', session_ttl, 'NX')
local new_visit = new_session or marker_added
redis.call('EXPIRE', KEYS[14], session_ttl)
if new_visit then
  redis.call('HINCRBY', KEYS[2], 'visits', 1)
  redis.call('HINCRBY', KEYS[3], 'visits', 1)
  redis.call('HINCRBY', KEYS[16], 'visits', 1)
end
if new_session or redis.call('HEXISTS', KEYS[10], 'entry_version') == 0 then
  local session_started = not new_session and redis.call('HGET', KEYS[10], 'started_at') or at
  local visitor_type = visitor_first_seen == session_started and 'new' or 'old'
  local entry = {'started_at', at, 'start_day', day, 'start_hour', hour, 'site_id', site_id,
    'visitor_key', visitor, 'session_key', session_key, 'visitor_first_seen_at', visitor_first_seen,
    'visitor_type', visitor_type, 'cohort_first_bound', first_confirmed and '0' or '1',
    'entry_path', path, 'host', host, 'source_type', source_type,
    'source_domain', source_domain, 'entry_referrer', source_path, 'device', device, 'os', os,
    'browser', browser, 'search_keyword', search_keyword, 'search_engine', search_engine, 'entry_version', '1'}
  if new_session then
    redis.call('HSET', KEYS[10], unpack(entry))
  else
    -- 升级前的会话只补缺失字段，入口归因保留原值。
    for i = 1, #entry, 2 do redis.call('HSETNX', KEYS[10], entry[i], entry[i + 1]) end
  end
end
local previous_pages = tonumber(redis.call('HGET', KEYS[10], 'page_views') or '0')
local card_counted = redis.call('HGET', KEYS[10], 'card_counted') == '1'
local visit_day, visit_hour, previous_visit_pages
if new_visit then
  visit_day, visit_hour, previous_visit_pages = day, hour, 0
  card_counted = false
  redis.call('HSET', KEYS[10], 'visit_day', day, 'visit_hour', hour, 'visit_started_ms', event_ms,
    'visit_closed_ms', '', 'visit_duration_ms', 0, 'card_counted', '0')
else
  visit_day = redis.call('HGET', KEYS[10], 'visit_day') or redis.call('HGET', KEYS[10], 'start_day') or day
  visit_hour = redis.call('HGET', KEYS[10], 'visit_hour') or redis.call('HGET', KEYS[10], 'start_hour') or hour
  previous_visit_pages = tonumber(redis.call('HGET', KEYS[10], 'visit_pages') or '')
  if not previous_visit_pages then previous_visit_pages = previous_pages end
end
local card_day_key = start_bucket(KEYS[2], visit_day)
local card_hour_key = start_bucket(KEYS[3], visit_hour)
if new_visit then
  local day_ready = prepare_card_bucket(card_day_key)
  local hour_ready = prepare_card_bucket(card_hour_key)
  if day_ready and hour_ready then
    redis.call('HINCRBY', card_day_key, 'card_sessions', 1)
    redis.call('HINCRBY', card_hour_key, 'card_sessions', 1)
    redis.call('HINCRBY', card_day_key, 'card_revision', 1)
    redis.call('HINCRBY', card_hour_key, 'card_revision', 1)
    redis.call('HSET', KEYS[10], 'card_counted', '1')
  else
    redis.call('HSET', KEYS[10], 'card_counted', '0')
  end
elseif card_counted then
  if previous_visit_pages == 1 then
    local day_ready = prepare_card_bucket(card_day_key)
    local hour_ready = prepare_card_bucket(card_hour_key)
    if day_ready and hour_ready then
      redis.call('HINCRBY', card_day_key, 'card_multi_sessions', 1)
      redis.call('HINCRBY', card_hour_key, 'card_multi_sessions', 1)
      redis.call('HINCRBY', card_day_key, 'card_revision', 1)
      redis.call('HINCRBY', card_hour_key, 'card_revision', 1)
    else
      redis.call('HSET', KEYS[10], 'card_counted', '0')
      mark_card_incomplete(card_day_key)
      mark_card_incomplete(card_hour_key)
    end
  end
else
  mark_card_incomplete(card_day_key)
  mark_card_incomplete(card_hour_key)
end
if new_visit then
  redis.call('HSET', KEYS[10], 'visit_pages', 1)
else
  if redis.call('HEXISTS', KEYS[10], 'visit_pages') == 0 then
    redis.call('HSET', KEYS[10], 'visit_pages', previous_pages)
  end
  redis.call('HINCRBY', KEYS[10], 'visit_pages', 1)
end
local last_ms = tonumber(redis.call('HGET', KEYS[10], 'last_seen_ms') or '0')
if event_ms >= last_ms then
  redis.call('HSET', KEYS[10], 'last_seen_at', at, 'last_seen_ms', event_ms, 'last_page_view_id', page_view_id,
    'ip_address', ip_address, 'ip_seen_ms', event_ms, 'user_agent', user_agent, 'country', country, 'region', region,
    'city', city, 'isp', isp)
end
redis.call('HINCRBY', KEYS[10], 'page_views', 1)
redis.call('EXPIRE', KEYS[10], session_detail_ttl)
if new_visit and search_keyword ~= '' then
  local search_horizon = event_ms - session_detail_ttl * 1000
  redis.call('ZREMRANGEBYSCORE', search_index, '-inf', search_horizon)
  redis.call('ZADD', search_index, event_ms, session_key)
  redis.call('EXPIRE', search_index, session_detail_ttl)
end
local expired = redis.call('ZRANGEBYSCORE', KEYS[15], '-inf', dirty_score - session_detail_ttl * 1000, 'LIMIT', 0, 128)
if #expired > 0 then redis.call('ZREM', KEYS[15], unpack(expired)) end
redis.call('ZADD', KEYS[15], 'GT', event_ms, session_key)
redis.call('EXPIRE', KEYS[15], session_detail_ttl)
redis.call('RPUSH', KEYS[21], path)
redis.call('LTRIM', KEYS[21], -20, -1)
redis.call('EXPIRE', KEYS[21], session_detail_ttl)

redis.call('HINCRBY', KEYS[19], 'pv', 1)
redis.call('HSET', KEYS[19], 'site_id', site_id, 'ip_address', ip_address, 'country', country,
  'region', region, 'city', city, 'isp', isp, 'updated_at', at)
if new_visit then
  redis.call('HINCRBY', KEYS[19], 'visits', 1)
end
redis.call('PFADD', KEYS[20], visitor)
redis.call('EXPIRE', KEYS[19], aggregate_ttl)
redis.call('EXPIRE', KEYS[20], aggregate_ttl)

local dirty = {KEYS[2], KEYS[3], KEYS[4], KEYS[5], KEYS[19], KEYS[20]}
if card_day_key ~= KEYS[2] then dirty[#dirty + 1] = card_day_key end
if card_hour_key ~= KEYS[3] then dirty[#dirty + 1] = card_hour_key end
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
    if (dimension ~= 'visitor_type_v2' or dimension_value == cohort) and (only_new_visit ~= '1' or new_visit) then
      redis.call('HINCRBY', dimension_key, 'pv', 1)
      redis.call('HSET', dimension_key, 'site_id', site_id, 'bucket_date', day,
        'dimension', dimension, 'dimension_hash', dimension_hash,
        'dimension_key', dimension_value, 'label', label, 'updated_at', at)
      if new_visit then
        redis.call('HINCRBY', dimension_key, 'visits', 1)
      end
      redis.call('PFADD', uv_key, visitor)
      redis.call('PFADD', ip_key, ip_hash)
      redis.call('EXPIRE', dimension_key, aggregate_ttl)
      redis.call('EXPIRE', uv_key, aggregate_ttl)
      redis.call('EXPIRE', ip_key, aggregate_ttl)
      dirty[#dirty + 1] = dimension_key
      dirty[#dirty + 1] = uv_key
      dirty[#dirty + 1] = ip_key
    end
  end
end
redis.call('SADD', KEYS[11], unpack(dirty))
redis.call('ZADD', KEYS[12], 'NX', dirty_score, KEYS[11])
redis.call('EXPIRE', KEYS[11], 86400)
redis.call('EXPIRE', KEYS[12], 86400)
redis.call('SET', page_owner, session_key, 'EX', session_detail_ttl)
redis.call('SET', KEYS[1], '1', 'EX', ARGV[1])
return 1
`)

var applyPageLeave = redis.NewScript(siteGuard + validateHotKeys + `
local status = site_status(KEYS[#KEYS - 1])
if status then return status end
if redis.call('EXISTS', KEYS[1]) ~= 0 then
  return 0
end
local aggregate_ttl = tonumber(ARGV[2])
local site_id = ARGV[3]
local session_key = ARGV[4]
local at = ARGV[5]
local duration = ARGV[6]
local scroll = tonumber(ARGV[7])
local dirty_score = ARGV[8]
local session_detail_ttl = tonumber(ARGV[9])
local page_id = ARGV[10]
local event_ms = tonumber(ARGV[11])
local session = redis.call('HMGET', KEYS[4], 'started_at', 'start_day', 'start_hour', 'ended_at', 'last_page_view_id',
  'last_seen_ms', 'ended_ms', 'visit_day', 'visit_hour', 'visit_started_ms', 'visit_closed_ms', 'visit_duration_ms', 'card_counted')
if not session[1] then return -1 end
if page_id ~= '' then
  local owner = redis.call('GET', KEYS[7])
  if owner and owner ~= session_key then return 0 end
  -- 升级前的会话只保存最后一个页面浏览 ID。
  if not owner and session[5] ~= page_id then return -1 end
  if not owner and session[4] and not session[6] then return 0 end
end

local function start_bucket(key, bucket)
  if not bucket then return key end
  return string.match(key, '^(.*:)') .. bucket
end
local function mark_card_incomplete(key)
  if redis.call('EXISTS', key) == 0 then return end
  if redis.call('HGET', key, 'card_complete') ~= '0' then
    redis.call('HSET', key, 'card_complete', '0')
    redis.call('HINCRBY', key, 'card_revision', 1)
  end
end
local visit_day = session[8]
if not visit_day or visit_day == '' then visit_day = session[2] end
local visit_hour = session[9]
if not visit_hour or visit_hour == '' then visit_hour = session[3] end
local tracked_visit = session[10] and session[10] ~= ''
local visit_started_ms = tonumber(session[10] or '0')
if tracked_visit and visit_started_ms and event_ms < visit_started_ms then
  return 0
end
local first_close = tracked_visit and (not session[11] or session[11] == '') or (not tracked_visit and not session[4])
local day_key = start_bucket(KEYS[2], visit_day)
local hour_key = start_bucket(KEYS[3], visit_hour)
local day_ready = redis.call('EXISTS', day_key) == 1
local hour_ready = redis.call('EXISTS', hour_key) == 1
check_type(day_key, 'hash')
check_type(hour_key, 'hash')
check_type(KEYS[5], 'set')
check_type(KEYS[6], 'zset')
check_type(KEYS[8], 'zset')
for _, key in ipairs({day_key, hour_key}) do
  if first_close then redis.call('HINCRBY', key, 'sessions_closed', 1) end
  redis.call('HINCRBY', key, 'duration_ms', duration)
  redis.call('HINCRBY', key, 'scroll_depth', scroll)
  redis.call('HSET', key, 'updated_at', at, 'site_id', site_id)
  if redis.call('TTL', key) < aggregate_ttl then redis.call('EXPIRE', key, aggregate_ttl) end
end

local card_counted = session[13] == '1'
if card_counted then
  if day_ready and hour_ready then
    for _, key in ipairs({day_key, hour_key}) do
      if redis.call('HEXISTS', key, 'card_complete') == 0 then
        redis.call('HSET', key, 'card_complete', '0')
        redis.call('HINCRBY', key, 'card_revision', 1)
      end
    end
    if first_close then
      redis.call('HINCRBY', day_key, 'card_closed', 1)
      redis.call('HINCRBY', hour_key, 'card_closed', 1)
    end
    redis.call('HINCRBY', day_key, 'card_duration_ms', duration)
    redis.call('HINCRBY', hour_key, 'card_duration_ms', duration)
    redis.call('HINCRBY', day_key, 'card_revision', 1)
    redis.call('HINCRBY', hour_key, 'card_revision', 1)
  else
    redis.call('HSET', KEYS[4], 'card_counted', '0')
    mark_card_incomplete(day_key)
    mark_card_incomplete(hour_key)
  end
else
  mark_card_incomplete(day_key)
  mark_card_incomplete(hour_key)
end
if tracked_visit then
  redis.call('HINCRBY', KEYS[4], 'visit_duration_ms', duration)
  if first_close then redis.call('HSET', KEYS[4], 'visit_closed_ms', event_ms) end
end
redis.call('HINCRBY', KEYS[4], 'duration_ms', duration)
local old_scroll = tonumber(redis.call('HGET', KEYS[4], 'scroll_depth') or '0')
redis.call('HSET', KEYS[4], 'scroll_depth', math.max(old_scroll, scroll))
if event_ms >= tonumber(session[7] or '0') then
  redis.call('HSET', KEYS[4], 'ended_at', at, 'ended_ms', event_ms)
end
if event_ms >= tonumber(session[6] or '0') then
  redis.call('HSET', KEYS[4], 'last_seen_at', at, 'last_seen_ms', event_ms)
end
redis.call('EXPIRE', KEYS[4], session_detail_ttl)
redis.call('ZADD', KEYS[8], 'GT', event_ms, session_key)
redis.call('EXPIRE', KEYS[8], session_detail_ttl)
redis.call('EXPIRE', KEYS[9], ARGV[12])
redis.call('SADD', KEYS[5], day_key, hour_key)
redis.call('ZADD', KEYS[6], 'NX', dirty_score, KEYS[5])
redis.call('EXPIRE', KEYS[5], 86400)
if page_id ~= '' then redis.call('SET', KEYS[7], '', 'EX', session_detail_ttl) end
redis.call('SET', KEYS[1], '1', 'EX', ARGV[1])
return 1
`)

// 索引只续期本日；超出类型上限时留下哨兵，而不是让查询误以为结果完整。
const indexSpiderBucket = `
local function index_bucket(idx,key,ttl,cap)
  if redis.call('ZCARD',idx)<cap or redis.call('ZSCORE',idx,key) then
    redis.call('ZADD',idx,0,key)
  else
    redis.call('ZADD',idx,-1,'!overflow')
  end
  if redis.call('PTTL',idx)<ttl then redis.call('PEXPIRE',idx,ttl) end
end
`

var applySpiderEvent = redis.NewScript(siteGuard + validateHotKeys + indexSpiderBucket + `
local status = site_status(KEYS[#KEYS - 1])
if status then return status end
if redis.call('EXISTS', KEYS[1]) == 1 then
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
check_type(KEYS[2], 'hash')
check_type(KEYS[3], 'zset')
check_type(KEYS[4], 'set')
check_type(KEYS[5], 'zset')
-- 成员摘要与累计次数同键过期。首次遇到放不下的新成员后，该维度不再声称完整。
if redis.call('HEXISTS', KEYS[2], 'generation') == 0 then
  local generation = redis.sha1hex(ARGV[11])
  if redis.call('EXISTS', KEYS[2]) == 1 then generation = 'legacy:' .. generation end
  redis.call('HSET', KEYS[2], 'generation', generation)
end
redis.call('HINCRBY', KEYS[2], 'crawls', 1)
local function member(kind, digest)
  if redis.call('HEXISTS', KEYS[2], kind .. '_full') == 1 then return end
  if digest ~= '' and redis.call('HEXISTS', KEYS[2], kind .. ':' .. digest) == 0 then
    if tonumber(redis.call('HGET', KEYS[2], kind .. '_size') or 0) >= tonumber(ARGV[12]) then
      redis.call('HSET', KEYS[2], kind .. '_full', 1)
      return
    end
    redis.call('HSET', KEYS[2], kind .. ':' .. digest, 1)
    local pos = redis.call('HINCRBY', KEYS[2], kind .. '_size', 1)
    redis.call('HSET', KEYS[2], kind .. '#' .. pos, digest)
  end
  redis.call('HINCRBY', KEYS[2], kind .. '_covered', 1)
end
member('p', path_hash)
member('i', ip_hash)
redis.call('HSET', KEYS[2], 'site_id', site_id, 'bucket_date', day, 'browser', browser,
  'browser_hash', browser_hash)
local first = redis.call('HGET', KEYS[2], 'first_at')
local last = redis.call('HGET', KEYS[2], 'last_at')
if not first or at < first then redis.call('HSET', KEYS[2], 'first_at', at) end
if not last or at > last then redis.call('HSET', KEYS[2], 'last_at', at) end
redis.call('EXPIRE', KEYS[2], detail_ttl)
index_bucket(KEYS[3],KEYS[2],detail_ttl*1000,tonumber(ARGV[13]))
redis.call('SADD', KEYS[4], KEYS[2])
redis.call('ZADD', KEYS[5], 'NX', score, KEYS[4])
redis.call('EXPIRE', KEYS[4], 604800)
redis.call('EXPIRE', KEYS[5], 604800)
redis.call('SET', KEYS[1], '1', 'EX', ARGV[1])
return 1
`)
