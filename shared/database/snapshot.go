package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

// SaveJSON 以原子替换写入 db 目录下的 JSON 快照。
// agents see: .agents/memories/codes/database-store.md#配置与缓存分开存储的理由
func SaveJSON(root *filesystem.Root, name string, value any) error {
	if root == nil {
		return errors.New("database: 根目录为空")
	}

	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("database: 序列化 %q 失败: %w", name, err)
	}

	if err := root.AtomicWrite(filepath.Join(filesystem.DirDB, name), append(data, '\n')); err != nil {
		return fmt.Errorf("database: 写入快照 %q 失败: %w", name, err)
	}

	return nil
}

// LoadJSON 读取 db 目录下的 JSON 快照。
func LoadJSON(root *filesystem.Root, name string, target any) error {
	if root == nil {
		return errors.New("database: 根目录为空")
	}

	data, err := root.ReadFile(filepath.Join(filesystem.DirDB, name))
	if err != nil {
		return fmt.Errorf("database: 读取快照 %q 失败: %w", name, err)
	}

	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("database: 解析快照 %q 失败: %w", name, err)
	}

	return nil
}
