package domain

import "errors"

// ErrPageViewPending 表示离开事件引用的页面浏览记录尚不可见。
var ErrPageViewPending = errors.New("page view pending")

// RobotRuleVersion 标识采集归一化时使用的蜘蛛/爬虫 User-Agent 识别规则。
// 修改识别规则时必须同步更新此版本；已入库的蜘蛛摘要不回溯重算。
const RobotRuleVersion = "2026-12-16"
