package database_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"org.dpdns.clevebitr/lumen/shared/database"
	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

func newStore(t *testing.T, opts database.Options) (*database.Store, *filesystem.Root) {
	t.Helper()

	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	t.Cleanup(func() { root.Close() })

	store, err := database.Open(root, opts)
	if err != nil {
		t.Fatalf("database.Open 失败: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	return store, root
}

func TestOpenRejectsNilRoot(t *testing.T) {
	if _, err := database.Open(nil, database.Options{}); err == nil {
		t.Fatal("空根目录应被拒绝")
	}
}

func TestOpenCreatesFile(t *testing.T) {
	_, root := newStore(t, database.Options{})

	info, err := root.Stat(filepath.Join(filesystem.DirDB, database.DefaultFile))
	if err != nil {
		t.Fatalf("库文件未建立: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("库文件不应为空")
	}
}

func TestMaxSizeDefaults(t *testing.T) {
	store, _ := newStore(t, database.Options{})
	if store.MaxSize() != database.DefaultMaxSize {
		t.Fatalf("默认上限 = %d，期望 %d", store.MaxSize(), database.DefaultMaxSize)
	}

	custom, _ := newStore(t, database.Options{MaxSize: 1 << 20})
	if custom.MaxSize() != 1<<20 {
		t.Fatalf("自定义上限被覆盖: %d", custom.MaxSize())
	}
}

func TestPutGetRoundTrip(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if err := store.Put("detail", "site:1", []byte(`{"title":"x"}`), 0); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}

	got, err := store.Get("detail", "site:1")
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if string(got) != `{"title":"x"}` {
		t.Fatalf("值 = %q", got)
	}
}

func TestGetMissing(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if _, err := store.Get("detail", "absent"); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound，得到 %v", err)
	}
	if _, err := store.Get("absent-bucket", "absent"); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("不存在的桶也应返回 ErrNotFound，得到 %v", err)
	}
}

func TestDelete(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if err := store.Put("detail", "k", []byte("v"), 0); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if err := store.Delete("detail", "k"); err != nil {
		t.Fatalf("Delete 失败: %v", err)
	}
	if _, err := store.Get("detail", "k"); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("删除后应不存在，得到 %v", err)
	}
	if err := store.Delete("detail", "k"); err != nil {
		t.Fatalf("删除不存在的键应返回 nil，得到 %v", err)
	}
}

func TestTTLExpiry(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if err := store.Put("cache", "k", []byte("v"), 20*time.Millisecond); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if _, err := store.Get("cache", "k"); err != nil {
		t.Fatalf("未过期时应可读: %v", err)
	}

	time.Sleep(40 * time.Millisecond)

	if _, err := store.Get("cache", "k"); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("过期后应返回 ErrNotFound，得到 %v", err)
	}
}

func TestNoTTLNeverExpires(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if err := store.Put("cache", "k", []byte("v"), 0); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}

	time.Sleep(20 * time.Millisecond)

	if _, err := store.Get("cache", "k"); err != nil {
		t.Fatalf("零 ttl 不应过期: %v", err)
	}
}

func TestUpdateCommitsAtomically(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	err := store.Update("batch", func(tx *database.Tx) error {
		if err := tx.Put("a", []byte("1"), 0); err != nil {
			return err
		}

		return tx.Put("b", []byte("2"), 0)
	})
	if err != nil {
		t.Fatalf("Update 失败: %v", err)
	}

	count, err := store.Count("batch")
	if err != nil {
		t.Fatalf("Count 失败: %v", err)
	}
	if count != 2 {
		t.Fatalf("键数量 = %d，期望 2", count)
	}
}

func TestUpdateRollsBackOnError(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	sentinel := errors.New("中途失败")
	err := store.Update("batch", func(tx *database.Tx) error {
		if err := tx.Put("a", []byte("1"), 0); err != nil {
			return err
		}

		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("错误应被包装保留，得到 %v", err)
	}

	if _, err := store.Get("batch", "a"); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("失败事务应回滚，得到 %v", err)
	}
}

func TestTxReadsOwnWrites(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	err := store.Update("batch", func(tx *database.Tx) error {
		if err := tx.Put("k", []byte("v"), 0); err != nil {
			return err
		}

		got, err := tx.Get("k")
		if err != nil {
			return err
		}
		if string(got) != "v" {
			t.Fatalf("事务内应读到刚写入的值，得到 %q", got)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("Update 失败: %v", err)
	}
}

func TestCountEmptyBucket(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	count, err := store.Count("absent")
	if err != nil {
		t.Fatalf("Count 失败: %v", err)
	}
	if count != 0 {
		t.Fatalf("不存在的桶应为 0，得到 %d", count)
	}
}

func TestReopenPreservesData(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	first, err := database.Open(root, database.Options{})
	if err != nil {
		t.Fatalf("首次 Open 失败: %v", err)
	}
	if err := first.Put("detail", "k", []byte("persisted"), 0); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	second, err := database.Open(root, database.Options{})
	if err != nil {
		t.Fatalf("再次 Open 失败: %v", err)
	}
	defer second.Close()

	got, err := second.Get("detail", "k")
	if err != nil {
		t.Fatalf("重开后读取失败: %v", err)
	}
	if string(got) != "persisted" {
		t.Fatalf("值 = %q", got)
	}
}

func TestSecondOpenInSameProcessRejected(t *testing.T) {
	store, root := newStore(t, database.Options{})
	_ = store

	second, err := database.Open(root, database.Options{Timeout: 100 * time.Millisecond})
	if err == nil {
		second.Close()

		t.Fatal("同一进程内重复打开同一库文件应被拒绝")
	}
}

func TestReopenAfterCloseAllowed(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	first, err := database.Open(root, database.Options{})
	if err != nil {
		t.Fatalf("首次 Open 失败: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	second, err := database.Open(root, database.Options{Timeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("关闭后应能重新打开: %v", err)
	}
	second.Close()
}

func TestGetReturnsCopy(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	if err := store.Put("detail", "k", []byte("original"), 0); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}

	first, err := store.Get("detail", "k")
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	first[0] = 'X'

	second, err := store.Get("detail", "k")
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if string(second) != "original" {
		t.Fatalf("修改返回值不应影响存储，得到 %q", second)
	}
}

func TestKeysReturnsSortedKeys(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	for _, key := range []string{"c", "a", "b"} {
		if err := store.Put("cookie", key, []byte("x"), 0); err != nil {
			t.Fatalf("Put 失败: %v", err)
		}
	}

	keys, err := store.Keys("cookie")
	if err != nil {
		t.Fatalf("Keys 失败: %v", err)
	}
	if len(keys) != 3 {
		t.Fatalf("键数 = %d，期望 3", len(keys))
	}

	sorted := true
	for i := 1; i < len(keys); i++ {
		if keys[i-1] > keys[i] {
			sorted = false
		}
	}
	if !sorted {
		t.Fatalf("bbolt 遍历应按字节序，得到 %v", keys)
	}
}

func TestKeysEmptyBucket(t *testing.T) {
	store, _ := newStore(t, database.Options{})

	keys, err := store.Keys("absent")
	if err != nil {
		t.Fatalf("Keys 不应报错: %v", err)
	}
	if len(keys) != 0 {
		t.Fatalf("应为空，得到 %v", keys)
	}
}
