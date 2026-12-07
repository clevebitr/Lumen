package site_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"org.dpdns.clevebitr/lumen/core/site"
	"org.dpdns.clevebitr/lumen/core/spider"
)

const validConfig = `{
  "sites": [
    {"key": "a", "name": "A", "type": 3, "api": "./a.js", "ext": {"region": "tw"}},
    {"key": "b", "name": "B", "type": 3, "api": "./b.js", "network": {"proxy": "socks5://127.0.0.1:1", "qps": 2}}
  ],
  "lives": [
    {"name": "源一", "url": "https://example.com/live.m3u"},
    {"name": "源二", "api": "./live.js"}
  ]
}`

func loadRegistry(t *testing.T) *site.Registry {
	t.Helper()

	registry, err := site.Load([]byte(validConfig), site.DefaultNetwork())
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}

	return registry
}

func TestLoadValid(t *testing.T) {
	registry := loadRegistry(t)

	sites := registry.Sites()
	if len(sites) != 2 {
		t.Fatalf("站点数 = %d", len(sites))
	}
	if sites[0].Key != "a" || sites[1].Key != "b" {
		t.Fatalf("站点点序应与配置一致: %+v", sites)
	}
	if lives := registry.Lives(); len(lives) != 2 {
		t.Fatalf("直播源数 = %d", len(lives))
	}
	if _, ok := registry.Site("absent"); ok {
		t.Fatal("未注册站点不应命中")
	}
}

func TestLoadRejectsUnsupportedType(t *testing.T) {
	raw := `{"sites": [{"key": "j", "name": "J", "type": 0, "api": "csp_J"}]}`

	_, err := site.Load([]byte(raw), site.DefaultNetwork())
	if spider.CodeOf(err) != spider.CodeSite {
		t.Fatalf("应返回 site 错误码，得到 %v", err)
	}
	if !strings.Contains(err.Error(), "仅支持脚本站") {
		t.Fatalf("错误文本应说明原因: %v", err)
	}
}

func TestLoadRejectsDuplicateKey(t *testing.T) {
	raw := `{"sites": [
		{"key": "a", "name": "A", "type": 3, "api": "./a.js"},
		{"key": "a", "name": "A2", "type": 3, "api": "./a2.js"}
	]}`

	if _, err := site.Load([]byte(raw), site.DefaultNetwork()); spider.CodeOf(err) != spider.CodeSite {
		t.Fatalf("重复 key 应报错，得到 %v", err)
	}
}

func TestLoadRejectsMissingFields(t *testing.T) {
	cases := []string{
		`{"sites": [{"name": "A", "type": 3, "api": "./a.js"}]}`,
		`{"sites": [{"key": "a", "type": 3, "api": "./a.js"}]}`,
		`{"sites": [{"key": "a", "name": "A", "type": 3}]}`,
	}
	for _, raw := range cases {
		if _, err := site.Load([]byte(raw), site.DefaultNetwork()); err == nil {
			t.Errorf("缺字段应报错: %s", raw)
		}
	}
}

func TestLoadRejectsEmptySites(t *testing.T) {
	if _, err := site.Load([]byte(`{"sites": []}`), site.DefaultNetwork()); err == nil {
		t.Fatal("空站点列表应报错")
	}
}

func TestLiveValidation(t *testing.T) {
	bad := []string{
		`{"sites": [{"key": "a", "name": "A", "type": 3, "api": "./a.js"}], "lives": [{"name": "x"}]}`,
		`{"sites": [{"key": "a", "name": "A", "type": 3, "api": "./a.js"}], "lives": [{"name": "x", "url": "u", "api": "a"}]}`,
	}
	for _, raw := range bad {
		if _, err := site.Load([]byte(raw), site.DefaultNetwork()); spider.CodeOf(err) != spider.CodeSite {
			t.Errorf("直播源配置应被拒绝: %s，得到 %v", raw, err)
		}
	}
}

func TestMergeNetworkOverrides(t *testing.T) {
	base := site.DefaultNetwork()
	base.Headers = map[string]string{"Referer": "https://base/", "X-Base": "1"}

	follow := false
	qps := 2
	merged := site.MergeNetwork(base, spider.Network{
		Proxy:          "http://127.0.0.1:7890",
		FollowRedirect: &follow,
		QPS:            &qps,
		Headers:        map[string]string{"Referer": "https://site/"},
	})

	if merged.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("代理未覆盖: %+v", merged)
	}
	if merged.FollowRedirect == nil || *merged.FollowRedirect {
		t.Fatal("重定向开关未覆盖为 false")
	}
	if merged.QPS == nil || *merged.QPS != 2 {
		t.Fatal("QPS 未覆盖")
	}
	if merged.Headers["Referer"] != "https://site/" || merged.Headers["X-Base"] != "1" {
		t.Fatalf("请求头应合并且站点优先: %+v", merged.Headers)
	}
	if merged.Profile != base.Profile {
		t.Fatal("未覆盖字段应继承基础层")
	}
}

func TestRegistryNetworkMerges(t *testing.T) {
	registry := loadRegistry(t)

	global := registry.Global()
	a := registry.Network("a")
	if a.Profile != global.Profile {
		t.Fatal("站点未配置时应继承全局")
	}

	b := registry.Network("b")
	if b.Proxy != "socks5://127.0.0.1:1" {
		t.Fatalf("站点代理未生效: %+v", b)
	}
	if b.QPS == nil || *b.QPS != 2 {
		t.Fatal("站点 QPS 未生效")
	}
}

// fakeRuntime 记录调用行为，用于校验调度语义。
type fakeRuntime struct {
	initCount  atomic.Int32
	closeCount atomic.Int32
	callCount  atomic.Int32
	active     atomic.Int32
	maxActive  atomic.Int32
	initErr    error
	delay      time.Duration
	lastInit   spider.InitInput
	mu         sync.Mutex
}

func (f *fakeRuntime) Init(_ context.Context, input spider.InitInput) error {
	f.initCount.Add(1)
	f.mu.Lock()
	f.lastInit = input
	f.mu.Unlock()

	return f.initErr
}

func (f *fakeRuntime) Call(_ context.Context, method string, payload json.RawMessage) (json.RawMessage, error) {
	f.callCount.Add(1)

	current := f.active.Add(1)
	for {
		maxSeen := f.maxActive.Load()
		if current <= maxSeen || f.maxActive.CompareAndSwap(maxSeen, current) {
			break
		}
	}
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	f.active.Add(-1)

	return json.RawMessage(`{"method":"` + method + `","payload":` + string(payload) + `}`), nil
}

func (f *fakeRuntime) Close() error {
	f.closeCount.Add(1)

	return nil
}

func newDispatcher(t *testing.T, runtime *fakeRuntime, factoryCount *atomic.Int32) *site.Dispatcher {
	t.Helper()

	registry := loadRegistry(t)
	factory := func(item site.Site) (site.Runtime, error) {
		if factoryCount != nil {
			factoryCount.Add(1)
		}

		return runtime, nil
	}

	dispatcher, err := site.NewDispatcher(registry, factory, spider.Capability{Proxy: true, ABI: 1})
	if err != nil {
		t.Fatalf("NewDispatcher 失败: %v", err)
	}

	return dispatcher
}

func TestDispatcherInitsOncePerSite(t *testing.T) {
	runtime := &fakeRuntime{}
	dispatcher := newDispatcher(t, runtime, nil)
	defer dispatcher.Close()

	ctx := context.Background()
	if _, err := dispatcher.Call(ctx, "a", spider.MethodHome, json.RawMessage(`{}`)); err != nil {
		t.Fatalf("首次调用失败: %v", err)
	}
	if _, err := dispatcher.Call(ctx, "a", spider.MethodCategory, json.RawMessage(`{"page":1}`)); err != nil {
		t.Fatalf("二次调用失败: %v", err)
	}

	if got := runtime.initCount.Load(); got != 1 {
		t.Fatalf("init 次数 = %d，期望 1", got)
	}
	if got := runtime.callCount.Load(); got != 2 {
		t.Fatalf("业务调用次数 = %d，期望 2", got)
	}

	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.lastInit.SiteKey != "a" {
		t.Fatalf("init 载荷站点 = %q", runtime.lastInit.SiteKey)
	}
	if !runtime.lastInit.Capability.Proxy {
		t.Fatal("能力位未下发")
	}
	if runtime.lastInit.Network.Profile == "" {
		t.Fatal("网络策略未下发")
	}
}

func TestDispatcherSerializesPerSite(t *testing.T) {
	runtime := &fakeRuntime{delay: 20 * time.Millisecond}
	dispatcher := newDispatcher(t, runtime, nil)
	defer dispatcher.Close()

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = dispatcher.Call(context.Background(), "a", spider.MethodHome, json.RawMessage(`{}`))
		}()
	}
	wg.Wait()

	if got := runtime.maxActive.Load(); got != 1 {
		t.Fatalf("同一站点的调用应串行，最大并发 = %d", got)
	}
}

func TestDispatcherRejectsUnknown(t *testing.T) {
	runtime := &fakeRuntime{}
	dispatcher := newDispatcher(t, runtime, nil)
	defer dispatcher.Close()

	ctx := context.Background()
	if _, err := dispatcher.Call(ctx, "a", "liveContent", nil); spider.CodeOf(err) != spider.CodeUnsupported {
		t.Fatalf("未登记方法应返回 unsupported，得到 %v", err)
	}
	if _, err := dispatcher.Call(ctx, "a", spider.MethodInit, nil); spider.CodeOf(err) != spider.CodeUnsupported {
		t.Fatalf("init 不可调度，得到 %v", err)
	}
	if _, err := dispatcher.Call(ctx, "absent", spider.MethodHome, nil); spider.CodeOf(err) != spider.CodeSite {
		t.Fatalf("未注册站点应返回 site 错误，得到 %v", err)
	}
	if runtime.initCount.Load() != 0 {
		t.Fatal("非法调用不应触发初始化")
	}
}

func TestDispatcherInitFailureDropsEntry(t *testing.T) {
	runtime := &fakeRuntime{initErr: errors.New("脚本语法错误")}
	var factoryCount atomic.Int32
	dispatcher := newDispatcher(t, runtime, &factoryCount)
	defer dispatcher.Close()

	_, err := dispatcher.Call(context.Background(), "a", spider.MethodHome, nil)
	if spider.CodeOf(err) != spider.CodeRule {
		t.Fatalf("初始化失败应按 rule 返回，得到 %v", err)
	}
	if runtime.closeCount.Load() != 1 {
		t.Fatalf("失败的运行时应被关闭，次数 = %d", runtime.closeCount.Load())
	}

	runtime.initErr = nil
	if _, err := dispatcher.Call(context.Background(), "a", spider.MethodHome, nil); err != nil {
		t.Fatalf("重试应重新建立运行时: %v", err)
	}
	if factoryCount.Load() != 2 {
		t.Fatalf("工厂调用次数 = %d，期望 2", factoryCount.Load())
	}
}

func TestDispatcherDestroyRecreates(t *testing.T) {
	runtime := &fakeRuntime{}
	var factoryCount atomic.Int32
	dispatcher := newDispatcher(t, runtime, &factoryCount)
	defer dispatcher.Close()

	ctx := context.Background()
	if _, err := dispatcher.Call(ctx, "a", spider.MethodHome, nil); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if err := dispatcher.CloseSite("a"); err != nil {
		t.Fatalf("CloseSite 失败: %v", err)
	}
	if runtime.closeCount.Load() != 1 {
		t.Fatalf("应关闭运行时，次数 = %d", runtime.closeCount.Load())
	}

	if _, err := dispatcher.Call(ctx, "a", spider.MethodHome, nil); err != nil {
		t.Fatalf("销毁后应可重建: %v", err)
	}
	if factoryCount.Load() != 2 {
		t.Fatalf("工厂调用次数 = %d，期望 2", factoryCount.Load())
	}
}

func TestDispatcherDestroyUnknownIsNoop(t *testing.T) {
	runtime := &fakeRuntime{}
	dispatcher := newDispatcher(t, runtime, nil)
	defer dispatcher.Close()

	if err := dispatcher.CloseSite("absent"); err != nil {
		t.Fatalf("未知站点销毁应返回 nil: %v", err)
	}
}

func TestDispatcherCloseClosesAll(t *testing.T) {
	runtime := &fakeRuntime{}
	dispatcher := newDispatcher(t, runtime, nil)

	ctx := context.Background()
	if _, err := dispatcher.Call(ctx, "a", spider.MethodHome, nil); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if _, err := dispatcher.Call(ctx, "b", spider.MethodHome, nil); err != nil {
		t.Fatalf("调用失败: %v", err)
	}

	if err := dispatcher.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}
	if runtime.closeCount.Load() != 2 {
		t.Fatalf("应关闭两个运行时，次数 = %d", runtime.closeCount.Load())
	}
}

func TestNewDispatcherRejectsNil(t *testing.T) {
	registry := loadRegistry(t)
	if _, err := site.NewDispatcher(nil, nil, spider.Capability{}); err == nil {
		t.Fatal("空注册表应被拒绝")
	}
	if _, err := site.NewDispatcher(registry, nil, spider.Capability{}); err == nil {
		t.Fatal("空工厂应被拒绝")
	}
}
