package redisrepo

import "github.com/redis/go-redis/v9"

var migrateDead = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then return 1 end
return redis.call('RENAMENX', KEYS[1], KEYS[2])`)

var publish = redis.NewScript(`
if redis.call('XLEN', KEYS[1]) >= tonumber(ARGV[1]) then return false end
return redis.call('XADD', KEYS[1], '*', unpack(ARGV, 2))`)

// 旧版工作器在 Stream 中留下了已确认的记录。分页时最多读取到消费组当前水位，
// 并保留所有待处理 ID，包括已确认区间中的空洞。每页都要重新检查水位。
var cleanAcknowledged = redis.NewScript(`
for _, group in ipairs(redis.call('XINFO', 'GROUPS', KEYS[1])) do
	local info = {}
	for i = 1, #group, 2 do info[group[i]] = group[i+1] end
	if info.name == ARGV[1] then
		local entries = redis.call('XRANGE', KEYS[1], ARGV[2], info['last-delivered-id'], 'COUNT', 128)
		local done = {}
		for _, entry in ipairs(entries) do
			if #redis.call('XPENDING', KEYS[1], ARGV[1], entry[1], entry[1], 1) == 0 then
				done[#done+1] = entry[1]
			end
		end
		if #done > 0 then redis.call('XDEL', KEYS[1], unpack(done)) end
		if #entries == 128 then return '(' .. entries[#entries][1] end
		return ''
	end
end
return redis.error_reply('NOGROUP ingestion group missing')`)

// 每次领取都会递增投递序号，即使多个副本使用相同的工作器名称也如此。
// 延迟完成的处理器无法结束后续处理器的任务。
const deliveryState = `
local pending = redis.call('XPENDING', KEYS[1], ARGV[1], ARGV[2], ARGV[2], 1)
local owns = #pending == 1 and pending[1][2] == ARGV[3] and pending[1][4] == tonumber(ARGV[4])
`

const checkDelivery = deliveryState + "if not owns then return 0 end\n"

var claim = redis.NewScript(deliveryState + `
if not owns then return {} end
local entries = redis.call('XCLAIM', KEYS[1], ARGV[1], ARGV[5], ARGV[6], ARGV[2])
if #entries == 0 then return {} end
return entries[1][2]`)

const releaseDelivery = `
redis.call('XACK', KEYS[1], ARGV[1], ARGV[2])
return redis.call('XDEL', KEYS[1], ARGV[2])`

// Lua 脚本后续操作遇到 ACL 错误时，不会回滚先前的写入。
const canRelease = `
if not redis.acl_check_cmd('XACK', KEYS[1], ARGV[1], ARGV[2]) or
   not redis.acl_check_cmd('XDEL', KEYS[1], ARGV[2]) then
	return redis.error_reply('NOPERM cannot release ingestion message')
end
`

var acknowledge = redis.NewScript(checkDelivery + canRelease + releaseDelivery)

var park = redis.NewScript(checkDelivery + `
redis.call('XCLAIM', KEYS[1], ARGV[1], ARGV[5], 0, ARGV[2], 'JUSTID')
return 1`)

var deadLetter = redis.NewScript(checkDelivery + canRelease + `
if redis.call('XLEN', KEYS[2]) >= tonumber(ARGV[5]) then
	return redis.error_reply('DLQFULL dead-letter stream full')
end
local entry = redis.call('XRANGE', KEYS[1], ARGV[2], ARGV[2])
	local fields = {'_source_id', ARGV[2], '_attempts', ARGV[6], '_error', 'processing_failed', '_error_code', ARGV[7]}
for i = 1, #entry[1][2], 2 do
	local key = entry[1][2][i]
	if string.sub(key, 1, 1) ~= '_' and key ~= 'ip_address' then
		fields[#fields+1] = key
		fields[#fields+1] = entry[1][2][i+1]
	end
end
redis.call('XADD', KEYS[2], '*', unpack(fields))
` + releaseDelivery)
