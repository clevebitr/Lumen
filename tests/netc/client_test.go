package netc_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	netc "org.dpdns.clevebitr/lumen/core/net"
)

func newClient(t *testing.T, opts netc.Options) *netc.Client {
	t.Helper()

	client, err := netc.NewClient(opts)
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}
	t.Cleanup(client.Close)

	return client
}

func bodyOf(t *testing.T, resp *netc.Response) string {
	t.Helper()
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}

	return string(data)
}

func TestNewClientDefaults(t *testing.T) {
	client := newClient(t, netc.Options{})

	if client.Profile() != netc.DefaultProfile {
		t.Fatalf("默认指纹 = %q，期望 %q", client.Profile(), netc.DefaultProfile)
	}
}

func TestNewClientRejectsUnknownProfile(t *testing.T) {
	if _, err := netc.NewClient(netc.Options{Profile: "netscape_4"}); err == nil {
		t.Fatal("未知指纹应被拒绝")
	}
}

func TestDoReturnsBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("hello"))
	}))
	defer server.Close()

	client := newClient(t, netc.Options{})
	resp, err := client.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("Do 失败: %v", err)
	}
	if resp.Status != http.StatusOK {
		t.Fatalf("状态码 = %d", resp.Status)
	}
	if got := bodyOf(t, resp); got != "hello" {
		t.Fatalf("响应体 = %q", got)
	}
}

func TestSessionAppliesHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(r.Header.Get("Referer") + "|" + r.Header.Get("X-Site")))
	}))
	defer server.Close()

	client := newClient(t, netc.Options{})
	session := client.NewSession(map[string]string{"Referer": "https://example.com/"})
	session.Set("X-Site", "demo")

	resp, err := session.Request(context.Background(), http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("Request 失败: %v", err)
	}
	if got := bodyOf(t, resp); got != "https://example.com/|demo" {
		t.Fatalf("请求头未送达，得到 %q", got)
	}
}

func TestCookiesPersistInClientJar(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("sid"); err != nil {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc"})
			w.Write([]byte("issued"))

			return
		}
		w.Write([]byte("seen"))
	}))
	defer server.Close()

	client := newClient(t, netc.Options{})
	if _, err := client.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL}); err != nil {
		t.Fatalf("首次请求失败: %v", err)
	}

	resp, err := client.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("二次请求失败: %v", err)
	}
	if got := bodyOf(t, resp); got != "seen" {
		t.Fatalf("Cookie 未自动回传，得到 %q", got)
	}
}

func TestDoHonorsContextCancel(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)

	client := newClient(t, netc.Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if _, err := client.Do(ctx, netc.Request{Method: http.MethodGet, URL: server.URL}); err == nil {
		t.Fatal("取消后应返回错误")
	}
}

func TestFollowRedirectOption(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("landed"))
	}))
	defer target.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer server.Close()

	plain := newClient(t, netc.Options{})
	resp, err := plain.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("Do 失败: %v", err)
	}
	if resp.Status != http.StatusFound {
		t.Fatalf("未开启跟随时应返回 302，得到 %d", resp.Status)
	}

	following := newClient(t, netc.Options{Follow: true})
	resp, err = following.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("Do 失败: %v", err)
	}
	if resp.Status != http.StatusOK {
		t.Fatalf("开启跟随后应返回 200，得到 %d", resp.Status)
	}
	if got := bodyOf(t, resp); got != "landed" {
		t.Fatalf("响应体 = %q", got)
	}
}
