package proxy_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	netc "org.dpdns.clevebitr/lumen/core/net"
	"org.dpdns.clevebitr/lumen/core/proxy"
)

func newServer(t *testing.T, opts proxy.Options) *proxy.Server {
	t.Helper()

	client, err := netc.NewClient(netc.Options{})
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}
	t.Cleanup(client.Close)

	server, err := proxy.New(client, opts)
	if err != nil {
		t.Fatalf("proxy.New 失败: %v", err)
	}
	if _, err := server.Start(); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	t.Cleanup(func() { server.Close() })

	return server
}

func fetch(t *testing.T, url string) (*http.Response, string) {
	t.Helper()

	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}

	return resp, string(data)
}

func TestStartBindsLoopback(t *testing.T) {
	server := newServer(t, proxy.Options{})

	base := server.BaseURL()
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatalf("应绑定回环地址，得到 %q", base)
	}
	if !strings.Contains(base, ":") {
		t.Fatalf("基址应含端口，得到 %q", base)
	}
}

func TestRegisterAndFetch(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("segment"))
	}))
	defer upstream.Close()

	server := newServer(t, proxy.Options{})
	path, err := server.Register(proxy.Target{URL: upstream.URL})
	if err != nil {
		t.Fatalf("Register 失败: %v", err)
	}

	resp, body := fetch(t, server.BaseURL()+path)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d", resp.StatusCode)
	}
	if body != "segment" {
		t.Fatalf("响应体 = %q", body)
	}
}

func TestTargetHeadersInjected(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") == "" || r.Header.Get("User-Agent") == "" {
			w.WriteHeader(http.StatusForbidden)

			return
		}
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	server := newServer(t, proxy.Options{})
	path, err := server.Register(proxy.Target{
		URL:     upstream.URL,
		Headers: map[string]string{"Referer": "https://site.example/", "User-Agent": "Mozilla/5.0"},
	})
	if err != nil {
		t.Fatalf("Register 失败: %v", err)
	}

	resp, body := fetch(t, server.BaseURL()+path)
	if resp.StatusCode != http.StatusOK || body != "ok" {
		t.Fatalf("注入头未生效: status=%d body=%q", resp.StatusCode, body)
	}
}

func TestRangePassthrough(t *testing.T) {
	payload := "0123456789"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "clip.ts", time.Now(), strings.NewReader(payload))
	}))
	defer upstream.Close()

	server := newServer(t, proxy.Options{})
	path, err := server.Register(proxy.Target{URL: upstream.URL})
	if err != nil {
		t.Fatalf("Register 失败: %v", err)
	}

	req, err := http.NewRequest(http.MethodGet, server.BaseURL()+path, nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Range", "bytes=2-4")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("应返回 206，得到 %d", resp.StatusCode)
	}
	if string(data) != "234" {
		t.Fatalf("分片内容 = %q", data)
	}
	if got := resp.Header.Get("Content-Range"); got == "" {
		t.Fatal("应回传 Content-Range")
	}
}

func TestCORSHeadersAndPreflight(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	server := newServer(t, proxy.Options{Origin: "*"})
	path, err := server.Register(proxy.Target{URL: upstream.URL})
	if err != nil {
		t.Fatalf("Register 失败: %v", err)
	}

	resp, _ := fetch(t, server.BaseURL()+path)
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Allow-Origin = %q", got)
	}
	if !strings.Contains(resp.Header.Get("Access-Control-Expose-Headers"), "Content-Range") {
		t.Fatalf("应暴露 Content-Range: %q", resp.Header.Get("Access-Control-Expose-Headers"))
	}

	req, err := http.NewRequest(http.MethodOptions, server.BaseURL()+path, nil)
	if err != nil {
		t.Fatalf("构造预检失败: %v", err)
	}
	preflight, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("预检失败: %v", err)
	}
	defer preflight.Body.Close()

	if preflight.StatusCode != http.StatusNoContent {
		t.Fatalf("预检应返回 204，得到 %d", preflight.StatusCode)
	}
	if !strings.Contains(preflight.Header.Get("Access-Control-Allow-Methods"), "GET") {
		t.Fatalf("应允许 GET: %q", preflight.Header.Get("Access-Control-Allow-Methods"))
	}
}

func TestUnknownTarget(t *testing.T) {
	server := newServer(t, proxy.Options{})

	resp, err := http.Get(server.BaseURL() + proxy.PathPrefix + "deadbeef")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("状态码 = %d，期望 404", resp.StatusCode)
	}
}

func TestExpiredTarget(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	server := newServer(t, proxy.Options{TTL: 30 * time.Millisecond})
	path, err := server.Register(proxy.Target{URL: upstream.URL})
	if err != nil {
		t.Fatalf("Register 失败: %v", err)
	}

	time.Sleep(60 * time.Millisecond)

	resp, err := http.Get(server.BaseURL() + path)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("过期目标应返回 404，得到 %d", resp.StatusCode)
	}
}

func TestLimitEvictsOldest(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	server := newServer(t, proxy.Options{Limit: 1})

	first, err := server.Register(proxy.Target{URL: upstream.URL})
	if err != nil {
		t.Fatalf("Register 失败: %v", err)
	}
	second, err := server.Register(proxy.Target{URL: upstream.URL})
	if err != nil {
		t.Fatalf("Register 失败: %v", err)
	}

	old, err := http.Get(server.BaseURL() + first)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	old.Body.Close()
	if old.StatusCode != http.StatusNotFound {
		t.Fatalf("最旧目标应被淘汰，得到 %d", old.StatusCode)
	}

	latest, body := fetch(t, server.BaseURL()+second)
	if latest.StatusCode != http.StatusOK || body != "ok" {
		t.Fatalf("最新目标应可用: status=%d body=%q", latest.StatusCode, body)
	}
}

func TestUpstreamFailureReturnsBadGateway(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := dead.URL
	dead.Close()

	server := newServer(t, proxy.Options{})
	path, err := server.Register(proxy.Target{URL: url})
	if err != nil {
		t.Fatalf("Register 失败: %v", err)
	}

	resp, err := http.Get(server.BaseURL() + path)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("上游失败应返回 502，得到 %d: %s", resp.StatusCode, fmt.Sprint(resp.StatusCode))
	}
}
