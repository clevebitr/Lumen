//go:build windows

package filesystem

// syncDir 在 Windows 上为空实现，重命名的持久性由文件自身落盘保证。
// agents see: .agents/memories/codes/filesystem-root.md#Windows 目录落盘
func (r *Root) syncDir(dir string) error {
	return nil
}
