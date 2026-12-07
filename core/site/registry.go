package site

import (
	"org.dpdns.clevebitr/lumen/core/spider"
)

// Registry 为站点与直播源的只读注册表。
type Registry struct {
	global spider.Network
	sites  map[string]Site
	order  []string
	lives  []Live
}

// Load 解析并校验配置，全局网络策略作为站点缺省值。
// agents see: .agents/memories/codes/site-registry.md#类型校验与重复键
func Load(raw []byte, global spider.Network) (*Registry, error) {
	config, err := decode(raw)
	if err != nil {
		return nil, err
	}
	if len(config.Sites) == 0 {
		return nil, spider.NewError(spider.CodeSite, "配置未包含任何站点")
	}

	registry := &Registry{
		global: global,
		sites:  make(map[string]Site, len(config.Sites)),
		order:  make([]string, 0, len(config.Sites)),
		lives:  make([]Live, 0, len(config.Lives)),
	}

	for _, item := range config.Sites {
		if err := item.Validate(); err != nil {
			return nil, err
		}
		if _, exists := registry.sites[item.Key]; exists {
			return nil, spider.NewErrorf(spider.CodeSite, "站点 key %q 重复", item.Key)
		}

		registry.sites[item.Key] = item
		registry.order = append(registry.order, item.Key)
	}

	for _, item := range config.Lives {
		if err := item.Validate(); err != nil {
			return nil, err
		}
		registry.lives = append(registry.lives, item)
	}

	return registry, nil
}

// Site 按 key 返回站点。
func (r *Registry) Site(key string) (Site, bool) {
	item, ok := r.sites[key]

	return item, ok
}

// Sites 按配置顺序返回全部站点。
func (r *Registry) Sites() []Site {
	out := make([]Site, 0, len(r.order))
	for _, key := range r.order {
		out = append(out, r.sites[key])
	}

	return out
}

// Lives 返回全部直播源。
func (r *Registry) Lives() []Live {
	return append([]Live(nil), r.lives...)
}

// Network 返回站点合并后的网络策略。
func (r *Registry) Network(key string) spider.Network {
	item, ok := r.sites[key]
	if !ok {
		return r.global
	}

	return MergeNetwork(r.global, item.Network)
}

// Global 返回全局网络策略。
func (r *Registry) Global() spider.Network {
	return r.global
}
