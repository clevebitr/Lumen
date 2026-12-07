package site

import (
	"context"
	"encoding/json"
	"sync"

	"org.dpdns.clevebitr/lumen/core/spider"
)

// Runtime 为站点的脚本运行时，由 core/engine/js 实现。
type Runtime interface {
	Init(ctx context.Context, input spider.InitInput) error
	Call(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, error)
	Close() error
}

// Factory 为运行时构造函数。
type Factory func(site Site) (Runtime, error)

// entry 为站点的运行时条目，同一站点的调用串行执行。
type entry struct {
	runtime     Runtime
	initialized bool
	mu          sync.Mutex
}

// Dispatcher 按方法表把调用分派到站点运行时。
// agents see: .agents/memories/codes/site-dispatch.md#按站点串行与延迟初始化
type Dispatcher struct {
	registry   *Registry
	factory    Factory
	capability spider.Capability

	mu      sync.Mutex
	entries map[string]*entry
}

// NewDispatcher 构造调度器，注册表与工厂不可为空。
func NewDispatcher(registry *Registry, factory Factory, capability spider.Capability) (*Dispatcher, error) {
	if registry == nil {
		return nil, spider.NewError(spider.CodeSite, "注册表为空")
	}
	if factory == nil {
		return nil, spider.NewError(spider.CodeSite, "运行时工厂为空")
	}

	return &Dispatcher{
		registry:   registry,
		factory:    factory,
		capability: capability,
		entries:    make(map[string]*entry),
	}, nil
}

// Call 调用站点方法，destroy 用于释放单个站点。
func (d *Dispatcher) Call(ctx context.Context, siteKey, method string, payload json.RawMessage) (json.RawMessage, error) {
	if !spider.IsKnown(method) {
		return nil, spider.NewErrorf(spider.CodeUnsupported, "未知方法 %q", method)
	}
	if method == spider.MethodDestroy {
		return nil, d.CloseSite(siteKey)
	}
	if !spider.IsDispatchable(method) {
		return nil, spider.NewErrorf(spider.CodeUnsupported, "方法 %q 不可由宿主调度", method)
	}

	item, ok := d.registry.Site(siteKey)
	if !ok {
		return nil, spider.NewErrorf(spider.CodeSite, "站点 %q 未注册", siteKey)
	}

	target, err := d.entryFor(item)
	if err != nil {
		return nil, err
	}

	out, initFailed, err := target.call(ctx, item.Key, d.registry.Network(item.Key), d.capability, method, payload)
	if initFailed {
		d.drop(item.Key)
	}

	return out, err
}

// call 在站点锁内完成初始化与方法调用。
func (e *entry) call(ctx context.Context, siteKey string, network spider.Network,
	capability spider.Capability, method string, payload json.RawMessage) (json.RawMessage, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.initialized {
		input := spider.InitInput{SiteKey: siteKey, Network: network, Capability: capability}
		if err := e.runtime.Init(ctx, input); err != nil {
			return nil, true, spider.Wrap(spider.CodeRule, err)
		}
		e.initialized = true
	}

	if err := ctx.Err(); err != nil {
		return nil, false, spider.Wrap(spider.CodeTimeout, err)
	}

	out, err := e.runtime.Call(ctx, method, payload)
	if err != nil {
		return nil, false, spider.Wrap(spider.CodeRule, err)
	}

	return out, false, nil
}

// CloseSite 释放单个站点的运行时。
func (d *Dispatcher) CloseSite(siteKey string) error {
	d.mu.Lock()
	target, ok := d.entries[siteKey]
	delete(d.entries, siteKey)
	d.mu.Unlock()

	if !ok {
		return nil
	}

	target.mu.Lock()
	defer target.mu.Unlock()

	if target.runtime == nil {
		return nil
	}

	return spider.Wrap(spider.CodeRuntime, target.runtime.Close())
}

// Close 释放全部运行时。
func (d *Dispatcher) Close() error {
	d.mu.Lock()
	keys := make([]string, 0, len(d.entries))
	for key := range d.entries {
		keys = append(keys, key)
	}
	d.mu.Unlock()

	var first error
	for _, key := range keys {
		if err := d.CloseSite(key); err != nil && first == nil {
			first = err
		}
	}

	return first
}

// entryFor 取或建立站点条目。
func (d *Dispatcher) entryFor(item Site) (*entry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if existing, ok := d.entries[item.Key]; ok {
		return existing, nil
	}

	runtime, err := d.factory(item)
	if err != nil {
		return nil, spider.Wrap(spider.CodeRuntime, err)
	}

	created := &entry{runtime: runtime}
	d.entries[item.Key] = created

	return created, nil
}

// drop 丢弃站点条目并关闭运行时。
func (d *Dispatcher) drop(siteKey string) {
	d.mu.Lock()
	target, ok := d.entries[siteKey]
	delete(d.entries, siteKey)
	d.mu.Unlock()

	if !ok || target.runtime == nil {
		return
	}

	_ = target.runtime.Close()
}
