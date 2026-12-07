package spider

import "encoding/json"

// Capability 为内核下发给规则的环境能力。
type Capability struct {
	Challenge   bool   `json:"challenge"`
	Files       bool   `json:"files"`
	Proxy       bool   `json:"proxy"`
	HostVersion string `json:"hostVersion"`
	ABI         int    `json:"abi"`
}

// Network 为站点网络策略，字段为零值时继承上层配置。
type Network struct {
	Profile        string            `json:"profile,omitempty"`
	Proxy          string            `json:"proxy,omitempty"`
	DoH            string            `json:"doh,omitempty"`
	ForceHTTP1     *bool             `json:"forceHTTP1,omitempty"`
	FollowRedirect *bool             `json:"followRedirect,omitempty"`
	Retries        *int              `json:"retries,omitempty"`
	Concurrency    *int              `json:"concurrency,omitempty"`
	QPS            *int              `json:"qps,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
}

// InitInput 为 init 方法的载荷。
type InitInput struct {
	SiteKey    string          `json:"siteKey"`
	Ext        json.RawMessage `json:"ext,omitempty"`
	Network    Network         `json:"network"`
	Capability Capability      `json:"capability"`
}

// HomeInput 为首页载荷。
type HomeInput struct {
	Filter bool `json:"filter"`
}

// CategoryInput 为分类载荷。
type CategoryInput struct {
	TypeID string            `json:"typeId"`
	Page   int               `json:"page"`
	Filter bool              `json:"filter"`
	Extend map[string]string `json:"extend,omitempty"`
}

// DetailInput 为详情载荷，ids 保留输入顺序与重复。
type DetailInput struct {
	IDs []string `json:"ids"`
}

// SearchInput 为搜索载荷。
type SearchInput struct {
	Keyword string `json:"keyword"`
	Quick   bool   `json:"quick"`
	Page    int    `json:"page"`
}

// PlayInput 为播放载荷。
type PlayInput struct {
	Flag     string   `json:"flag"`
	ID       string   `json:"id"`
	VIPFlags []string `json:"vipFlags,omitempty"`
}

// ProxyInput 为反代回调的载荷。
type ProxyInput struct {
	Params map[string]string `json:"params"`
}

// LiveInput 为直播源载荷，URL 为空时由规则自行决定来源。
type LiveInput struct {
	URL string `json:"url,omitempty"`
}

// HomeOutput 为首页出参。
type HomeOutput struct {
	Class   []Class             `json:"class"`
	Filters map[string][]Filter `json:"filters,omitempty"`
	List    []Vod               `json:"list,omitempty"`
}

// HomeVideoOutput 为首页推荐位出参。
type HomeVideoOutput struct {
	List []Vod `json:"list"`
}

// CategoryOutput 为分类出参。
type CategoryOutput struct {
	Page      int   `json:"page"`
	PageCount int   `json:"pagecount"`
	Limit     int   `json:"limit"`
	Total     int   `json:"total"`
	List      []Vod `json:"list"`
}

// DetailOutput 为详情出参。
type DetailOutput struct {
	List []Vod `json:"list"`
}

// SearchOutput 为搜索出参。
type SearchOutput struct {
	List []Vod `json:"list"`
}

// LiveOutput 为直播出参，正文可能是分组 JSON，也可能是 TXT 或 M3U 原文。
type LiveOutput struct {
	Content string `json:"content"`
}
