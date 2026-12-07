// Package spider 定义爬虫方法表、载荷结构与错误码。
package spider

// 方法名，与宿主侧 LumenCall 的 method 一一对应。
const (
	MethodInit      = "init"
	MethodHome      = "home"
	MethodHomeVideo = "homeVideo"
	MethodCategory  = "category"
	MethodDetail    = "detail"
	MethodSearch    = "search"
	MethodPlay      = "play"
	MethodProxy     = "proxy"
	MethodLive      = "live"
	MethodDestroy   = "destroy"
)

// dispatchable 为宿主可直接调度的业务方法。
var dispatchable = map[string]struct{}{
	MethodHome:      {},
	MethodHomeVideo: {},
	MethodCategory:  {},
	MethodDetail:    {},
	MethodSearch:    {},
	MethodPlay:      {},
	MethodProxy:     {},
	MethodLive:      {},
}

// IsKnown 判断方法名是否属于契约。
func IsKnown(method string) bool {
	switch method {
	case MethodInit, MethodHome, MethodHomeVideo, MethodCategory, MethodDetail,
		MethodSearch, MethodPlay, MethodProxy, MethodLive, MethodDestroy:
		return true
	}

	return false
}

// IsDispatchable 判断方法是否可由宿主调度，init 与 destroy 由内核内部处理。
func IsDispatchable(method string) bool {
	_, ok := dispatchable[method]

	return ok
}
