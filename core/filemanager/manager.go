// Package filemanager 提供按命名空间管理的文件存储。
package filemanager

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

// 默认配额与文件后缀。
const (
	DefaultMaxBytes   = 32 << 20
	DefaultMaxEntries = 512
	entrySuffix       = ".dat"
	maxKeyLength      = 512
)

// ErrNotFound 表示条目不存在或已过期。
var ErrNotFound = errors.New("filemanager: 条目不存在")

// Options 为管理器构造参数，零值字段取默认值。
type Options struct {
	MaxBytes   int64
	MaxEntries int
	TTL        time.Duration
}

// Entry 为命名空间内的一条记录。
type Entry struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// Manager 在单个根目录内按命名空间管理文件。
// agents see: .agents/memories/codes/filemanager-manager.md#命名空间的命名与映射
type Manager struct {
	root *filesystem.Root
	opts Options

	mu sync.Mutex
}

// New 构造管理器，根目录不可为空。
func New(root *filesystem.Root, opts Options) (*Manager, error) {
	if root == nil {
		return nil, errors.New("filemanager: 根目录为空")
	}

	opts = normalize(opts)
	if err := root.MkdirAll(filesystem.DirFiles, 0o755); err != nil {
		return nil, err
	}

	return &Manager{root: root, opts: opts}, nil
}

// Save 原子写入条目，随后按配额收缩。
func (m *Manager) Save(space, key string, data []byte) error {
	rel, err := m.path(space, key)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.root.AtomicWrite(rel, data); err != nil {
		return err
	}

	_, err = m.enforceLocked(space)

	return err
}

// Load 读取条目，已过期时视作不存在。
func (m *Manager) Load(space, key string) ([]byte, error) {
	rel, err := m.path(space, key)
	if err != nil {
		return nil, err
	}

	data, err := m.root.ReadFile(rel)
	if err != nil {
		return nil, wrapRead(key, err)
	}

	if m.expired(rel, time.Now()) {
		return nil, ErrNotFound
	}

	return data, nil
}

// Delete 删除条目，不存在时返回 nil。
func (m *Manager) Delete(space, key string) error {
	rel, err := m.path(space, key)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	return m.root.RemoveAll(rel)
}

// List 返回命名空间内的条目，按修改时间升序。
func (m *Manager) List(space string) ([]Entry, error) {
	if err := validSpace(space); err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	return m.listLocked(space)
}

// Sweep 删除过期的条目，返回删除数量。
func (m *Manager) Sweep(space string, now time.Time) (int, error) {
	if err := validSpace(space); err != nil {
		return 0, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	entries, err := m.listLocked(space)
	if err != nil {
		return 0, err
	}

	removed := 0
	for _, entry := range entries {
		if m.opts.TTL <= 0 || now.Sub(entry.ModTime) <= m.opts.TTL {
			continue
		}
		if err := m.removeEntry(space, entry.Key); err != nil {
			return removed, err
		}
		removed++
	}

	return removed, nil
}

// Size 返回命名空间的字节总量与条目数。
func (m *Manager) Size(space string) (int64, int, error) {
	entries, err := m.List(space)
	if err != nil {
		return 0, 0, err
	}

	var total int64
	for _, entry := range entries {
		total += entry.Size
	}

	return total, len(entries), nil
}

// enforceLocked 按条目数与字节上限淘汰最旧条目，调用方须持锁。
// agents see: .agents/memories/codes/filemanager-manager.md#配额淘汰按修改时间
func (m *Manager) enforceLocked(space string) (int, error) {
	entries, err := m.listLocked(space)
	if err != nil {
		return 0, err
	}

	var total int64
	for _, entry := range entries {
		total += entry.Size
	}

	removed := 0
	for len(entries) > m.opts.MaxEntries || total > m.opts.MaxBytes {
		oldest := entries[0]
		entries = entries[1:]
		total -= oldest.Size

		if err := m.removeEntry(space, oldest.Key); err != nil {
			return removed, err
		}
		removed++
	}

	return removed, nil
}

// listLocked 读取命名空间条目，调用方须持锁。
func (m *Manager) listLocked(space string) ([]Entry, error) {
	dir := filepath.Join(filesystem.DirFiles, space)

	items, err := m.root.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}

		return nil, err
	}

	entries := make([]Entry, 0, len(items))
	for _, item := range items {
		if item.IsDir() || !strings.HasSuffix(item.Name(), entrySuffix) {
			continue
		}

		key, err := decodeName(strings.TrimSuffix(item.Name(), entrySuffix))
		if err != nil {
			continue
		}

		info, err := item.Info()
		if err != nil {
			continue
		}

		entries = append(entries, Entry{Key: key, Size: info.Size(), ModTime: info.ModTime()})
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].ModTime.Before(entries[j].ModTime) })

	return entries, nil
}

// expired 判断条目是否已超过有效期。
func (m *Manager) expired(rel string, now time.Time) bool {
	if m.opts.TTL <= 0 {
		return false
	}

	info, err := m.root.Stat(rel)
	if err != nil {
		return true
	}

	return now.Sub(info.ModTime()) > m.opts.TTL
}

// removeEntry 删除指定键对应的文件。
func (m *Manager) removeEntry(space, key string) error {
	rel, err := m.path(space, key)
	if err != nil {
		return err
	}

	return m.root.RemoveAll(rel)
}

// path 校验命名空间并生成条目路径。
func (m *Manager) path(space, key string) (string, error) {
	if err := validSpace(space); err != nil {
		return "", err
	}
	if key == "" {
		return "", errors.New("filemanager: 键为空")
	}
	if len(key) > maxKeyLength {
		return "", fmt.Errorf("filemanager: 键长度超过 %d 字节", maxKeyLength)
	}

	return filepath.Join(filesystem.DirFiles, space, encodeName(key)+entrySuffix), nil
}

// encodeName 将键编码为跨平台安全的文件名。
func encodeName(key string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(key))
}

// decodeName 还原文件名对应的键。
func decodeName(name string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(name)
	if err != nil {
		return "", err
	}

	return string(raw), nil
}

// validSpace 校验命名空间名，只允许字母、数字、连字符与下划线。
func validSpace(space string) error {
	if space == "" {
		return errors.New("filemanager: 命名空间为空")
	}

	for _, r := range space {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			continue
		default:
			return fmt.Errorf("filemanager: 命名空间 %q 含非法字符", space)
		}
	}

	return nil
}

// wrapRead 统一读取错误，不存在时映射为 ErrNotFound。
func wrapRead(key string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}

	return err
}

// normalize 补齐未设置的选项。
func normalize(opts Options) Options {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = DefaultMaxEntries
	}

	return opts
}
