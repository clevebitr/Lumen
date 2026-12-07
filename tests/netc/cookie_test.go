package netc_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	netc "org.dpdns.clevebitr/lumen/core/net"
	"org.dpdns.clevebitr/lumen/shared/database"
	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

func newCookieStore(t *testing.T) *netc.DatabaseStore {
	t.Helper()

	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	t.Cleanup(func() { root.Close() })

	store, err := database.Open(root, database.Options{})
	if err != nil {
		t.Fatalf("database.Open 失败: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	cookies, err := netc.NewDatabaseStore(store)
	if err != nil {
		t.Fatalf("NewDatabaseStore 失败: %v", err)
	}

	return cookies
}

func sessionServer(t *testing.T) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("sid"); err != nil {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			w.Write([]byte("issued"))

			return
		}
		w.Write([]byte("seen"))
	}))
	t.Cleanup(server.Close)

	return server
}

func TestDatabaseStoreRoundTrip(t *testing.T) {
	store := newCookieStore(t)

	want := []netc.Cookie{
		{Name: "sid", Value: "abc", Domain: "example.com", Path: "/", Secure: true},
		{Name: "lang", Value: "zh", Domain: "example.com", Path: "/"},
	}
	if err := store.Save("site:a", want); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	got, err := store.Load("site:a")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if len(got) != 2 || got[0].Name != "sid" || got[1].Value != "zh" {
		t.Fatalf("读回内容不符: %+v", got)
	}
}

func TestDatabaseStoreLoadMissing(t *testing.T) {
	store := newCookieStore(t)

	got, err := store.Load("site:absent")
	if err != nil {
		t.Fatalf("缺失时不应报错: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("应返回空记录，得到 %+v", got)
	}
}

func TestDatabaseStoreRejectsNil(t *testing.T) {
	if _, err := netc.NewDatabaseStore(nil); err == nil {
		t.Fatal("空存储应被拒绝")
	}
}

func TestCookiePersistsAcrossClients(t *testing.T) {
	server := sessionServer(t)
	store := newCookieStore(t)

	first, err := netc.NewClient(netc.Options{Scope: "site:a", Store: store})
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}
	resp, err := first.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("首次请求失败: %v", err)
	}
	if got := bodyOf(t, resp); got != "issued" {
		t.Fatalf("首次应答 = %q", got)
	}
	first.Close()

	second, err := netc.NewClient(netc.Options{Scope: "site:a", Store: store})
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}
	defer second.Close()

	resp, err = second.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("二次请求失败: %v", err)
	}
	if got := bodyOf(t, resp); got != "seen" {
		t.Fatalf("重建客户端后 Cookie 应被恢复，得到 %q", got)
	}
}

func TestCookieScopeIsolation(t *testing.T) {
	server := sessionServer(t)
	store := newCookieStore(t)

	first, err := netc.NewClient(netc.Options{Scope: "site:a", Store: store})
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}
	resp, err := first.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("首次请求失败: %v", err)
	}
	bodyOf(t, resp)
	first.Close()

	other, err := netc.NewClient(netc.Options{Scope: "site:b", Store: store})
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}
	defer other.Close()

	resp, err = other.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("跨作用域请求失败: %v", err)
	}
	if got := bodyOf(t, resp); got != "issued" {
		t.Fatalf("不同作用域不应共享 Cookie，得到 %q", got)
	}
}

func TestCookieStoreOnlyUsedWithScope(t *testing.T) {
	server := sessionServer(t)
	store := newCookieStore(t)

	client, err := netc.NewClient(netc.Options{Store: store})
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}
	defer client.Close()

	resp, err := client.Do(context.Background(), netc.Request{Method: http.MethodGet, URL: server.URL})
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	bodyOf(t, resp)

	stored, err := store.Load("")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if len(stored) != 0 {
		t.Fatalf("未指定作用域时不应落库，得到 %+v", stored)
	}
}

func TestPersistedCookieSurvivesExpiryField(t *testing.T) {
	store := newCookieStore(t)
	expiry := time.Now().Add(time.Hour).UTC().Round(time.Second)

	if err := store.Save("site:a", []netc.Cookie{{Name: "sid", Value: "abc", Domain: "example.com", Path: "/", Expires: expiry}}); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	got, err := store.Load("site:a")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if len(got) != 1 || !got[0].Expires.Equal(expiry) {
		t.Fatalf("过期时间未保留: %+v", got)
	}
}

func TestExpiredCookiesDroppedOnSave(t *testing.T) {
	store := newCookieStore(t)

	past := time.Now().Add(-time.Hour)
	cookies := []netc.Cookie{
		{Name: "dead", Value: "x", Domain: "example.com", Path: "/", Expires: past},
		{Name: "alive", Value: "y", Domain: "example.com", Path: "/", Expires: time.Now().Add(time.Hour)},
		{Name: "session", Value: "z", Domain: "example.com", Path: "/"},
	}
	if err := store.Save("site:a", cookies); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	got, err := store.Load("site:a")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("应保留 2 条，得到 %+v", got)
	}
	for _, item := range got {
		if item.Name == "dead" {
			t.Fatal("过期项不应落盘")
		}
	}
}

func TestCookieStoreDeleteScope(t *testing.T) {
	store := newCookieStore(t)

	if err := store.Save("site:a", []netc.Cookie{{Name: "sid", Value: "1", Domain: "example.com", Path: "/"}}); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	if err := store.Delete("site:a"); err != nil {
		t.Fatalf("Delete 失败: %v", err)
	}

	got, err := store.Load("site:a")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("作用域删除后应为空，得到 %+v", got)
	}
}

func TestCookieStoreListScopes(t *testing.T) {
	store := newCookieStore(t)

	if err := store.Save("site:a", []netc.Cookie{
		{Name: "sid", Value: "1", Domain: "example.com", Path: "/"},
		{Name: "lang", Value: "zh", Domain: "example.com", Path: "/"},
	}); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	if err := store.Save("site:b", []netc.Cookie{{Name: "sid", Value: "2", Domain: "other.com", Path: "/"}}); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	scopes, err := store.List()
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(scopes) != 2 {
		t.Fatalf("作用域数 = %d，期望 2: %+v", len(scopes), scopes)
	}

	counts := map[string]int{}
	for _, scope := range scopes {
		counts[scope.Name] = scope.Count
		if scope.Updated.IsZero() {
			t.Fatalf("作用域 %q 缺少更新时间", scope.Name)
		}
	}
	if counts["site:a"] != 2 || counts["site:b"] != 1 {
		t.Fatalf("数量不符: %+v", counts)
	}
}

func TestCookieStoreListEmpty(t *testing.T) {
	store := newCookieStore(t)

	scopes, err := store.List()
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(scopes) != 0 {
		t.Fatalf("空存储应返回空列表，得到 %+v", scopes)
	}
}
