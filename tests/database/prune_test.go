package database_test

import (
	"testing"
	"time"

	"org.dpdns.clevebitr/lumen/shared/database"
)

func TestSweepRemovesExpired(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if err := store.Put("cache", "short", []byte("v"), 10*time.Millisecond); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if err := store.Put("cache", "long", []byte("v"), 0); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}

	time.Sleep(30 * time.Millisecond)

	removed, err := store.Sweep("cache", time.Now())
	if err != nil {
		t.Fatalf("Sweep 失败: %v", err)
	}
	if removed != 1 {
		t.Fatalf("删除数量 = %d，期望 1", removed)
	}

	count, err := store.Count("cache")
	if err != nil {
		t.Fatalf("Count 失败: %v", err)
	}
	if count != 1 {
		t.Fatalf("剩余数量 = %d，期望 1", count)
	}
}

func TestSweepEmptyBucket(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	removed, err := store.Sweep("absent", time.Now())
	if err != nil {
		t.Fatalf("Sweep 不应报错: %v", err)
	}
	if removed != 0 {
		t.Fatalf("删除数量 = %d，期望 0", removed)
	}
}

func TestEnforceDropsOldestAccessed(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	keys := []string{"k1", "k2", "k3", "k4", "k5"}
	for _, key := range keys {
		if err := store.Put("cache", key, []byte("v"), 0); err != nil {
			t.Fatalf("Put 失败: %v", err)
		}
		// 让访问时间可区分，避免同一毫秒内并列。
		time.Sleep(3 * time.Millisecond)
	}

	removed, err := store.Enforce("cache", 2, time.Now())
	if err != nil {
		t.Fatalf("Enforce 失败: %v", err)
	}
	if removed != 3 {
		t.Fatalf("删除数量 = %d，期望 3", removed)
	}

	for _, key := range []string{"k4", "k5"} {
		if _, err := store.Get("cache", key); err != nil {
			t.Fatalf("%q 应被保留: %v", key, err)
		}
	}
	for _, key := range []string{"k1", "k2", "k3"} {
		if _, err := store.Get("cache", key); err == nil {
			t.Fatalf("%q 应被剔除", key)
		}
	}
}

func TestEnforceRemovesExpiredBeforeCapacity(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if err := store.Put("cache", "expired", []byte("v"), 10*time.Millisecond); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	for _, key := range []string{"a", "b"} {
		if err := store.Put("cache", key, []byte("v"), 0); err != nil {
			t.Fatalf("Put 失败: %v", err)
		}
	}

	time.Sleep(30 * time.Millisecond)

	removed, err := store.Enforce("cache", 5, time.Now())
	if err != nil {
		t.Fatalf("Enforce 失败: %v", err)
	}
	if removed != 1 {
		t.Fatalf("只应删除过期项，删除数量 = %d", removed)
	}

	count, err := store.Count("cache")
	if err != nil {
		t.Fatalf("Count 失败: %v", err)
	}
	if count != 2 {
		t.Fatalf("剩余数量 = %d，期望 2", count)
	}
}

func TestEnforceZeroLimit(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	for _, key := range []string{"a", "b"} {
		if err := store.Put("cache", key, []byte("v"), 0); err != nil {
			t.Fatalf("Put 失败: %v", err)
		}
	}

	removed, err := store.Enforce("cache", 0, time.Now())
	if err != nil {
		t.Fatalf("Enforce 失败: %v", err)
	}
	if removed != 2 {
		t.Fatalf("删除数量 = %d，期望 2", removed)
	}
}

func TestEnforceUnderLimitKeepsAll(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if err := store.Put("cache", "only", []byte("v"), 0); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}

	removed, err := store.Enforce("cache", 10, time.Now())
	if err != nil {
		t.Fatalf("Enforce 失败: %v", err)
	}
	if removed != 0 {
		t.Fatalf("未超限不应删除，得到 %d", removed)
	}
}

func TestEnforceEmptyBucket(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	removed, err := store.Enforce("absent", 1, time.Now())
	if err != nil {
		t.Fatalf("Enforce 不应报错: %v", err)
	}
	if removed != 0 {
		t.Fatalf("删除数量 = %d，期望 0", removed)
	}
}
