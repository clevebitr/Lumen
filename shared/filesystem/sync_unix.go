//go:build !windows

package filesystem

import "fmt"

// syncDir 落盘目录项，使重命名在掉电后仍可见。
func (r *Root) syncDir(dir string) error {
	f, err := r.root.Open(dir)
	if err != nil {
		return fmt.Errorf("filesystem: 打开目录 %q 失败: %w", dir, err)
	}
	defer f.Close()

	if err := f.Sync(); err != nil {
		return fmt.Errorf("filesystem: 落盘目录 %q 失败: %w", dir, err)
	}

	return nil
}
