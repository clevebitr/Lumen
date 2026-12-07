package database

import (
	"errors"
	"fmt"
	"sort"
	"time"

	bolt "go.etcd.io/bbolt"
)

// liveEntry 为扫描得到的未过期记录。
type liveEntry struct {
	key    []byte
	access time.Time
}

// scanResult 为一次桶扫描的结果。
type scanResult struct {
	expired [][]byte
	live    []liveEntry
}

// Sweep 删除桶内已过期的记录，返回删除数量。
func (s *Store) Sweep(bucket string, now time.Time) (int, error) {
	removed := 0

	err := s.db.Update(func(tx *bolt.Tx) error {
		target := tx.Bucket([]byte(bucket))
		if target == nil {
			return nil
		}

		removed = 0
		for _, key := range collect(target, now).expired {
			if err := target.Delete(key); err != nil {
				return err
			}
			removed++
		}

		return nil
	})
	if err != nil {
		return removed, fmt.Errorf("database: 清理 %q 失败: %w", bucket, err)
	}

	return removed, nil
}

// Enforce 先清理过期记录，再按访问时间剔除至不超过 limit。
// agents see: .agents/memories/codes/database-prune.md#按访问时间剔除的代价
func (s *Store) Enforce(bucket string, limit int, now time.Time) (int, error) {
	if limit < 0 {
		limit = 0
	}

	removed := 0

	err := s.db.Update(func(tx *bolt.Tx) error {
		target := tx.Bucket([]byte(bucket))
		if target == nil {
			return nil
		}

		removed = 0
		scan := collect(target, now)
		for _, key := range scan.expired {
			if err := target.Delete(key); err != nil {
				return err
			}
			removed++
		}

		sort.Slice(scan.live, func(i, j int) bool {
			return scan.live[i].access.Before(scan.live[j].access)
		})
		for len(scan.live) > limit {
			if err := target.Delete(scan.live[0].key); err != nil {
				return err
			}
			scan.live = scan.live[1:]
			removed++
		}

		return nil
	})
	if err != nil {
		return removed, fmt.Errorf("database: 收缩 %q 失败: %w", bucket, err)
	}

	return removed, nil
}

// collect 扫描桶并区分过期与未过期记录。
func collect(target *bolt.Bucket, now time.Time) scanResult {
	var result scanResult

	cursor := target.Cursor()
	for key, raw := cursor.First(); key != nil; key, raw = cursor.Next() {
		record, err := decodeEntry(raw, now)
		if errors.Is(err, ErrNotFound) {
			result.expired = append(result.expired, append([]byte(nil), key...))

			continue
		}
		if err != nil {
			continue
		}

		result.live = append(result.live, liveEntry{
			key:    append([]byte(nil), key...),
			access: record.access,
		})
	}

	return result
}
