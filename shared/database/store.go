// Package database 提供 bbolt 支撑的本地键值存储与 JSON 快照。
package database

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

// 库文件位置与默认参数。
const (
	DefaultFile    = "kernel.db"
	DefaultMaxSize = 64 << 20
	DefaultTimeout = 2 * time.Second
	DefaultMmap    = 4 << 20

	accessRefresh = 5 * time.Minute
	valueHeader   = 16
)

// ErrNotFound 表示键不存在或已过期。
var ErrNotFound = errors.New("database: 键不存在")

// openedPaths 记录本进程已打开的库文件，弥补平台锁语义的差异。
var (
	openedMu    sync.Mutex
	openedPaths = make(map[string]struct{})
)

// Options 为存储构造参数，零值字段取默认值。
type Options struct {
	MaxSize     int
	Timeout     time.Duration
	InitialMmap int
}

// Store 为单写多读的本地键值存储。
// agents see: .agents/memories/codes/database-store.md#mmap 与文件尺寸的平台差异
type Store struct {
	db      *bolt.DB
	options Options
}

// Open 打开或建立库文件，独占锁获取超时即返回错误。
func Open(root *filesystem.Root, opts Options) (*Store, error) {
	if root == nil {
		return nil, errors.New("database: 根目录为空")
	}

	opts = normalize(opts)
	path := root.Path(filepath.Join(filesystem.DirDB, DefaultFile))
	if err := reserve(path); err != nil {
		return nil, err
	}

	db, err := bolt.Open(path, 0o600, &bolt.Options{
		Timeout:         opts.Timeout,
		MaxSize:         opts.MaxSize,
		InitialMmapSize: opts.InitialMmap,
		FreelistType:    bolt.FreelistMapType,
	})
	if err != nil {
		release(path)

		return nil, fmt.Errorf("database: 打开库文件失败: %w", err)
	}

	// 目录项落盘失败不视为致命，库内容已由 bbolt 自行落盘。
	_ = root.SyncDir(filesystem.DirDB)

	return &Store{db: db, options: opts}, nil
}

// Close 关闭库文件并释放进程内占用。
func (s *Store) Close() error {
	defer release(s.db.Path())

	if err := s.db.Close(); err != nil {
		return fmt.Errorf("database: 关闭库文件失败: %w", err)
	}

	return nil
}

// reserve 占位库文件路径，避免同进程重复打开。
// agents see: .agents/memories/codes/database-store.md#平台锁语义差异与进程内互斥
func reserve(path string) error {
	openedMu.Lock()
	defer openedMu.Unlock()

	if _, ok := openedPaths[path]; ok {
		return fmt.Errorf("database: 库文件 %q 已在本进程内打开", path)
	}
	openedPaths[path] = struct{}{}

	return nil
}

// release 释放库文件路径占位。
func release(path string) {
	openedMu.Lock()
	defer openedMu.Unlock()

	delete(openedPaths, path)
}

// MaxSize 返回库文件尺寸上限。
func (s *Store) MaxSize() int {
	return s.options.MaxSize
}

// Get 读取未过期的值，未命中或已过期返回 ErrNotFound。
func (s *Store) Get(bucket, key string) ([]byte, error) {
	var (
		value []byte
		stale bool
	)

	err := s.db.View(func(tx *bolt.Tx) error {
		target := tx.Bucket([]byte(bucket))
		if target == nil {
			return ErrNotFound
		}
		raw := target.Get([]byte(key))
		if raw == nil {
			return ErrNotFound
		}

		record, err := decodeEntry(raw, time.Now())
		if err != nil {
			return err
		}
		value = append([]byte(nil), record.value...)
		stale = time.Since(record.access) >= accessRefresh

		return nil
	})
	if err != nil {
		return nil, err
	}
	if stale {
		s.touch(bucket, key)
	}

	return value, nil
}

// Put 写入值，ttl 为零表示不过期。
func (s *Store) Put(bucket, key string, value []byte, ttl time.Duration) error {
	return s.Update(bucket, func(tx *Tx) error {
		return tx.Put(key, value, ttl)
	})
}

// Delete 删除键，键不存在时返回 nil。
func (s *Store) Delete(bucket, key string) error {
	return s.Update(bucket, func(tx *Tx) error {
		return tx.Delete(key)
	})
}

// Update 在单事务内执行批量操作，仅提交时落盘一次。
func (s *Store) Update(bucket string, fn func(tx *Tx) error) error {
	err := s.db.Update(func(tx *bolt.Tx) error {
		target, err := tx.CreateBucketIfNotExists([]byte(bucket))
		if err != nil {
			return fmt.Errorf("database: 建立桶 %q 失败: %w", bucket, err)
		}

		return fn(&Tx{bucket: target, now: time.Now()})
	})
	if err != nil {
		return fmt.Errorf("database: 事务失败: %w", err)
	}

	return nil
}

// Count 返回桶内键数量，桶不存在时为零。
func (s *Store) Count(bucket string) (int, error) {
	var count int

	err := s.db.View(func(tx *bolt.Tx) error {
		if target := tx.Bucket([]byte(bucket)); target != nil {
			count = target.Stats().KeyN
		}

		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("database: 统计 %q 失败: %w", bucket, err)
	}

	return count, nil
}

// touch 回写访问时间，失败不影响读取结果。
func (s *Store) touch(bucket, key string) {
	_ = s.Update(bucket, func(tx *Tx) error {
		return tx.Touch(key)
	})
}

// Keys 返回桶内全部键，桶不存在时为空。
func (s *Store) Keys(bucket string) ([]string, error) {
	var keys []string

	err := s.db.View(func(tx *bolt.Tx) error {
		target := tx.Bucket([]byte(bucket))
		if target == nil {
			return nil
		}

		return target.ForEach(func(key, _ []byte) error {
			keys = append(keys, string(key))

			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("database: 列举 %q 失败: %w", bucket, err)
	}

	return keys, nil
}

// normalize 补齐未设置的选项。
func normalize(opts Options) Options {
	if opts.MaxSize <= 0 {
		opts.MaxSize = DefaultMaxSize
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.InitialMmap <= 0 {
		opts.InitialMmap = DefaultMmap
	}

	return opts
}

// record 为解码后的记录。
type record struct {
	value  []byte
	expire time.Time
	access time.Time
}

// encodeEntry 将过期时间、访问时间与值编码为单条记录。
func encodeEntry(value []byte, expire, access time.Time) []byte {
	out := make([]byte, valueHeader+len(value))
	binary.BigEndian.PutUint64(out[0:8], millis(expire))
	binary.BigEndian.PutUint64(out[8:16], millis(access))
	copy(out[valueHeader:], value)

	return out
}

// decodeEntry 解码记录，已过期时返回 ErrNotFound。
func decodeEntry(raw []byte, now time.Time) (record, error) {
	if len(raw) < valueHeader {
		return record{}, fmt.Errorf("database: 记录长度不足 %d 字节", valueHeader)
	}

	expire := fromMillis(binary.BigEndian.Uint64(raw[0:8]))
	if !expire.IsZero() && !now.Before(expire) {
		return record{}, ErrNotFound
	}

	return record{
		value:  raw[valueHeader:],
		expire: expire,
		access: fromMillis(binary.BigEndian.Uint64(raw[8:16])),
	}, nil
}

// millis 将时间转为 UTC 毫秒，零值保持为零。
func millis(at time.Time) uint64 {
	if at.IsZero() {
		return 0
	}

	return uint64(at.UTC().UnixMilli())
}

// fromMillis 将 UTC 毫秒还原为时间，零值还原为零时间。
func fromMillis(value uint64) time.Time {
	if value == 0 {
		return time.Time{}
	}

	return time.UnixMilli(int64(value)).UTC()
}
