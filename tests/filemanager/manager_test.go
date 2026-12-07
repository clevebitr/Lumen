package filemanager_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"org.dpdns.clevebitr/lumen/core/filemanager"
	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

func newManager(t *testing.T, opts filemanager.Options) *filemanager.Manager {
	t.Helper()

	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	t.Cleanup(func() { root.Close() })

	manager, err := filemanager.New(root, opts)
	if err != nil {
		t.Fatalf("filemanager.New 失败: %v", err)
	}

	return manager
}

func TestNewRejectsNilRoot(t *testing.T) {
	if _, err := filemanager.New(nil, filemanager.Options{}); err == nil {
		t.Fatal("空根目录应被拒绝")
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	if err := manager.Save("rules", "site:a", []byte("payload")); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	got, err := manager.Load("rules", "site:a")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if string(got) != "payload" {
		t.Fatalf("内容 = %q", got)
	}
}

func TestSaveOverwrites(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	if err := manager.Save("rules", "k", []byte("first")); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	if err := manager.Save("rules", "k", []byte("second")); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	got, err := manager.Load("rules", "k")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if string(got) != "second" {
		t.Fatalf("内容 = %q", got)
	}
}

func TestLoadMissing(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	if _, err := manager.Load("rules", "absent"); !errors.Is(err, filemanager.ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound，得到 %v", err)
	}
}

func TestKeyWithReservedChars(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	keys := []string{"site:1/play", `a\b`, `a:b*c?d"e<f>g|h`, "中文键"}
	for _, key := range keys {
		if err := manager.Save("rules", key, []byte(key)); err != nil {
			t.Fatalf("键 %q 保存失败: %v", key, err)
		}
	}

	for _, key := range keys {
		got, err := manager.Load("rules", key)
		if err != nil {
			t.Fatalf("键 %q 读取失败: %v", key, err)
		}
		if string(got) != key {
			t.Fatalf("键 %q 内容 = %q", key, got)
		}
	}
}

func TestListDecodesKeys(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	for _, key := range []string{"site:a", "site:b"} {
		if err := manager.Save("rules", key, []byte("x")); err != nil {
			t.Fatalf("Save 失败: %v", err)
		}
	}

	entries, err := manager.List("rules")
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("条目数 = %d，期望 2", len(entries))
	}

	seen := map[string]bool{}
	for _, entry := range entries {
		seen[entry.Key] = true
	}
	if !seen["site:a"] || !seen["site:b"] {
		t.Fatalf("键未正确还原: %+v", entries)
	}
}

func TestListEmptyNamespace(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	entries, err := manager.List("absent")
	if err != nil {
		t.Fatalf("空命名空间不应报错: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("应为空，得到 %+v", entries)
	}
}

func TestDelete(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	if err := manager.Save("rules", "k", []byte("x")); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	if err := manager.Delete("rules", "k"); err != nil {
		t.Fatalf("Delete 失败: %v", err)
	}
	if _, err := manager.Load("rules", "k"); !errors.Is(err, filemanager.ErrNotFound) {
		t.Fatalf("删除后应不存在，得到 %v", err)
	}
	if err := manager.Delete("rules", "k"); err != nil {
		t.Fatalf("重复删除应返回 nil: %v", err)
	}
}

func TestInvalidNamespaceRejected(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	bad := []string{"", "../escape", "a/b", "a:b", "中文"}
	for _, space := range bad {
		if err := manager.Save(space, "k", []byte("x")); err == nil {
			t.Errorf("命名空间 %q 应被拒绝", space)
		}
		if _, err := manager.List(space); err == nil {
			t.Errorf("List 应拒绝命名空间 %q", space)
		}
	}
}

func TestEmptyKeyRejected(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	if err := manager.Save("rules", "", []byte("x")); err == nil {
		t.Fatal("空键应被拒绝")
	}
}

func TestEnforceByEntries(t *testing.T) {
	manager := newManager(t, filemanager.Options{MaxEntries: 2})

	for i := range 5 {
		if err := manager.Save("cache", fmt.Sprintf("k%d", i), []byte("payload")); err != nil {
			t.Fatalf("Save 失败: %v", err)
		}
		// 让修改时间可区分，避免同一毫秒并列。
		time.Sleep(3 * time.Millisecond)
	}

	entries, err := manager.List("cache")
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("条目数 = %d，期望 2: %+v", len(entries), entries)
	}
	if entries[0].Key != "k3" || entries[1].Key != "k4" {
		t.Fatalf("应保留最新两条，得到 %+v", entries)
	}
}

func TestEnforceByBytes(t *testing.T) {
	manager := newManager(t, filemanager.Options{MaxBytes: 20})

	for i := range 6 {
		if err := manager.Save("cache", fmt.Sprintf("k%d", i), []byte("0123456789")); err != nil {
			t.Fatalf("Save 失败: %v", err)
		}
		time.Sleep(3 * time.Millisecond)
	}

	total, count, err := manager.Size("cache")
	if err != nil {
		t.Fatalf("Size 失败: %v", err)
	}
	if total > 20 {
		t.Fatalf("字节总量 %d 超过上限 20", total)
	}
	if count == 0 {
		t.Fatal("不应删空")
	}
}

func TestSweepRemovesExpired(t *testing.T) {
	manager := newManager(t, filemanager.Options{TTL: 30 * time.Millisecond})

	if err := manager.Save("cache", "old", []byte("x")); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	time.Sleep(60 * time.Millisecond)

	removed, err := manager.Sweep("cache", time.Now())
	if err != nil {
		t.Fatalf("Sweep 失败: %v", err)
	}
	if removed != 1 {
		t.Fatalf("删除数量 = %d，期望 1", removed)
	}

	if _, err := manager.Load("cache", "old"); !errors.Is(err, filemanager.ErrNotFound) {
		t.Fatalf("过期条目应不可读，得到 %v", err)
	}
}

func TestSweepKeepsFresh(t *testing.T) {
	manager := newManager(t, filemanager.Options{TTL: time.Hour})

	if err := manager.Save("cache", "fresh", []byte("x")); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	removed, err := manager.Sweep("cache", time.Now())
	if err != nil {
		t.Fatalf("Sweep 失败: %v", err)
	}
	if removed != 0 {
		t.Fatalf("未过期不应删除，得到 %d", removed)
	}
}

func TestNamespaceIsolation(t *testing.T) {
	manager := newManager(t, filemanager.Options{})

	if err := manager.Save("rules", "k", []byte("rules")); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	if err := manager.Save("cache", "k", []byte("cache")); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	rules, err := manager.Load("rules", "k")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	cache, err := manager.Load("cache", "k")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if string(rules) != "rules" || string(cache) != "cache" {
		t.Fatalf("命名空间未隔离: rules=%q cache=%q", rules, cache)
	}
}
