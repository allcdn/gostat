package hotstats

import "strconv"

// cardSnapshot 是站点聚合快照中可核验的会话质量字段。
// card_multi_sessions 单调递增，避免并发 Flusher 写入时把“第二页撤销跳出”回退。
type cardSnapshot struct {
	sessions, bounces, closed, durationMS int64
}

func readCardSnapshot(values map[string]string) (cardSnapshot, bool) {
	// 新写入路径必须显式标记完整。仅有 card_sessions 的历史/半成品快照不能作为精确跳出率证据。
	if values["card_complete"] != "1" {
		return cardSnapshot{}, false
	}
	visits, err := parseCardInt(values["visits"])
	if err != nil {
		return cardSnapshot{}, false
	}
	rawSessions, ok := values["card_sessions"]
	var sessions int64
	if ok {
		sessions, err = strconv.ParseInt(rawSessions, 10, 64)
		if err != nil || sessions < 0 {
			return cardSnapshot{}, false
		}
	} else if visits != 0 {
		return cardSnapshot{}, false
	}
	multi, err := strconv.ParseInt(values["card_multi_sessions"], 10, 64)
	if err != nil && values["card_multi_sessions"] != "" {
		return cardSnapshot{}, false
	}
	if multi < 0 || multi > sessions {
		return cardSnapshot{}, false
	}
	bounces := sessions - multi
	closed, err := parseCardInt(values["card_closed"])
	if err != nil || closed > sessions {
		return cardSnapshot{}, false
	}
	duration, err := parseCardInt(values["card_duration_ms"])
	if err != nil || duration < 0 {
		return cardSnapshot{}, false
	}
	return cardSnapshot{sessions: sessions, bounces: bounces, closed: closed, durationMS: duration}, true
}

func parseCardInt(value string) (int64, error) {
	if value == "" {
		return 0, nil
	}
	return strconv.ParseInt(value, 10, 64)
}
