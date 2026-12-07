// Package site 提供站点配置装载、网络策略合并与方法调度。
package site

import (
	"encoding/json"
	"fmt"

	"org.dpdns.clevebitr/lumen/core/net"
	"org.dpdns.clevebitr/lumen/core/spider"
)

// 站点类型取值，当前仅支持脚本。
const TypeScript = 3

// Config 为宿主下发的站点配置。
type Config struct {
	Sites []Site `json:"sites"`
	Lives []Live `json:"lives,omitempty"`
}

// Site 为单个站点配置。
type Site struct {
	Key        string          `json:"key"`
	Name       string          `json:"name"`
	Type       int             `json:"type"`
	API        string          `json:"api"`
	Ext        json.RawMessage `json:"ext,omitempty"`
	Searchable int             `json:"searchable,omitempty"`
	Timeout    int             `json:"timeout,omitempty"`
	Network    spider.Network  `json:"network,omitempty"`
}

// Live 为直播源配置，三者 url、api、groups 至少提供其一。
type Live struct {
	Name    string            `json:"name"`
	URL     string            `json:"url,omitempty"`
	API     string            `json:"api,omitempty"`
	Groups  json.RawMessage   `json:"groups,omitempty"`
	Ext     string            `json:"ext,omitempty"`
	Logo    string            `json:"logo,omitempty"`
	EPG     string            `json:"epg,omitempty"`
	UA      string            `json:"ua,omitempty"`
	Origin  string            `json:"origin,omitempty"`
	Referer string            `json:"referer,omitempty"`
	Header  map[string]string `json:"header,omitempty"`
	Timeout int               `json:"timeout,omitempty"`
}

// Validate 校验站点配置，非脚本类型直接报错而非忽略。
func (s Site) Validate() error {
	if s.Key == "" {
		return spider.NewError(spider.CodeSite, "站点缺少 key")
	}
	if s.Name == "" {
		return spider.NewErrorf(spider.CodeSite, "站点 %q 缺少 name", s.Key)
	}
	if s.Type != TypeScript {
		return spider.NewErrorf(spider.CodeSite, "站点 %q 的类型 %d 不受支持，仅支持脚本站", s.Key, s.Type)
	}
	if s.API == "" {
		return spider.NewErrorf(spider.CodeSite, "站点 %q 缺少 api", s.Key)
	}

	return nil
}

// Validate 校验收视源配置。
func (l Live) Validate() error {
	if l.Name == "" {
		return spider.NewError(spider.CodeSite, "直播源缺少 name")
	}
	provided := 0
	for _, value := range []string{l.URL, l.API} {
		if value != "" {
			provided++
		}
	}
	if len(l.Groups) > 0 {
		provided++
	}
	if provided != 1 {
		return spider.NewErrorf(spider.CodeSite, "直播源 %q 需在 url、api、groups 中恰好提供一项", l.Name)
	}

	return nil
}

// DefaultNetwork 返回未配置时的网络策略。
func DefaultNetwork() spider.Network {
	follow := true
	retries := 1
	concurrency := 4
	qps := 8

	return spider.Network{
		Profile:        netc.DefaultProfile,
		FollowRedirect: &follow,
		Retries:        &retries,
		Concurrency:    &concurrency,
		QPS:            &qps,
	}
}

// MergeNetwork 按字段合并网络策略，站点侧非空字段覆盖基础层。
func MergeNetwork(base, override spider.Network) spider.Network {
	merged := base
	if override.Profile != "" {
		merged.Profile = override.Profile
	}
	if override.Proxy != "" {
		merged.Proxy = override.Proxy
	}
	if override.DoH != "" {
		merged.DoH = override.DoH
	}
	if override.ForceHTTP1 != nil {
		merged.ForceHTTP1 = override.ForceHTTP1
	}
	if override.FollowRedirect != nil {
		merged.FollowRedirect = override.FollowRedirect
	}
	if override.Retries != nil {
		merged.Retries = override.Retries
	}
	if override.Concurrency != nil {
		merged.Concurrency = override.Concurrency
	}
	if override.QPS != nil {
		merged.QPS = override.QPS
	}
	if len(override.Headers) > 0 {
		merged.Headers = make(map[string]string, len(base.Headers)+len(override.Headers))
		for key, value := range base.Headers {
			merged.Headers[key] = value
		}
		for key, value := range override.Headers {
			merged.Headers[key] = value
		}
	}

	return merged
}

// decode 解析站点配置，未知字段忽略。
func decode(raw []byte) (Config, error) {
	var config Config
	if err := json.Unmarshal(raw, &config); err != nil {
		return Config{}, fmt.Errorf("site: 解析配置失败: %w", err)
	}

	return config, nil
}
