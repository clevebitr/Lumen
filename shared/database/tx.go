package database

import (
	"time"

	bolt "go.etcd.io/bbolt"
)

// Tx 为单事务内的操作集合。
type Tx struct {
	bucket *bolt.Bucket
	now    time.Time
}

// Get 读取未过期的值。
// agents see: .agents/memories/codes/database-store.md#值切片须在事务内复制
func (t *Tx) Get(key string) ([]byte, error) {
	raw := t.bucket.Get([]byte(key))
	if raw == nil {
		return nil, ErrNotFound
	}

	record, err := decodeEntry(raw, t.now)
	if err != nil {
		return nil, err
	}

	return append([]byte(nil), record.value...), nil
}

// Put 写入值，ttl 为零表示不过期。
func (t *Tx) Put(key string, value []byte, ttl time.Duration) error {
	expire := time.Time{}
	if ttl > 0 {
		expire = t.now.Add(ttl).UTC()
	}

	return t.bucket.Put([]byte(key), encodeEntry(value, expire, t.now))
}

// Delete 删除键，键不存在时返回 nil。
func (t *Tx) Delete(key string) error {
	return t.bucket.Delete([]byte(key))
}

// Touch 回写访问时间，保留原有值与过期时间。
func (t *Tx) Touch(key string) error {
	raw := t.bucket.Get([]byte(key))
	if raw == nil {
		return nil
	}

	record, err := decodeEntry(raw, t.now)
	if err != nil {
		return nil
	}

	return t.bucket.Put([]byte(key), encodeEntry(record.value, record.expire, t.now))
}
