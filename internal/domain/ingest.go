package domain

import "errors"

// ErrPageViewPending 表示离开事件引用的页面浏览记录尚不可见。
var ErrPageViewPending = errors.New("page view pending")
