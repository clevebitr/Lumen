// Package filesystem 提供受限于根目录的本地文件访问。
package filesystem

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 根目录下的标准子目录。
const (
	DirRules = "rules"
	DirTemp  = "tmp"
	DirLog   = "log"
	DirDB    = "db"
	DirFiles = "files"
)

// layout 为 New 时预先建立的子目录。
var layout = []string{DirRules, DirTemp, DirLog, DirDB, DirFiles}

// Root 为受限的目录访问视图，方法不越出根目录。
type Root struct {
	root *os.Root
	name string
}

// New 校验并建立根目录及其标准子目录。
func New(name string) (*Root, error) {
	if name == "" {
		return nil, errors.New("filesystem: 根目录为空")
	}
	if !filepath.IsAbs(name) {
		return nil, fmt.Errorf("filesystem: 根目录须为绝对路径，得到 %q", name)
	}

	name = filepath.Clean(name)
	if err := os.MkdirAll(name, 0o755); err != nil {
		return nil, fmt.Errorf("filesystem: 建立根目录 %q 失败: %w", name, err)
	}

	handle, err := os.OpenRoot(name)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 打开根目录 %q 失败: %w", name, err)
	}

	r := &Root{root: handle, name: name}
	for _, dir := range layout {
		if err := handle.MkdirAll(dir, 0o755); err != nil {
			handle.Close()

			return nil, fmt.Errorf("filesystem: 建立子目录 %q 失败: %w", dir, err)
		}
	}

	return r, nil
}

// Close 释放根目录句柄。
func (r *Root) Close() error {
	return r.root.Close()
}

// Name 返回根目录的绝对路径。
func (r *Root) Name() string {
	return r.name
}

// Sub 返回限定在子目录内的视图，持有独立句柄，须另行关闭。
func (r *Root) Sub(name string) (*Root, error) {
	if err := r.root.MkdirAll(name, 0o755); err != nil {
		return nil, fmt.Errorf("filesystem: 建立子目录 %q 失败: %w", name, err)
	}

	handle, err := r.root.OpenRoot(name)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 打开子目录 %q 失败: %w", name, err)
	}

	return &Root{root: handle, name: filepath.Join(r.name, filepath.Clean(name))}, nil
}

// Path 返回绝对路径，仅供展示或交给外部接口，不做越界校验。
// agents see: .agents/memories/codes/filesystem-root.md#绝对路径不承担越界防护
func (r *Root) Path(parts ...string) string {
	if len(parts) == 0 {
		return r.name
	}

	return filepath.Join(append([]string{r.name}, parts...)...)
}

// ReadFile 读取整个文件。
func (r *Root) ReadFile(name string) ([]byte, error) {
	data, err := r.root.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 读取 %q 失败: %w", name, err)
	}

	return data, nil
}

// WriteFile 写入文件，父目录不存在时建立；写入有中断残留的可能。
func (r *Root) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if err := r.mkdirParent(name); err != nil {
		return err
	}
	if err := r.root.WriteFile(name, data, perm); err != nil {
		return fmt.Errorf("filesystem: 写入 %q 失败: %w", name, err)
	}

	return nil
}

// AtomicWrite 经临时文件与重命名写入，读者不会见到半截内容。
func (r *Root) AtomicWrite(name string, data []byte) error {
	if err := r.mkdirParent(name); err != nil {
		return err
	}

	dir := filepath.Dir(name)
	tmp, err := tempName(dir)
	if err != nil {
		return err
	}
	if err := r.writeSync(tmp, data); err != nil {
		return fmt.Errorf("filesystem: 写入 %q 失败: %w", name, err)
	}
	if err := r.root.Rename(tmp, name); err != nil {
		r.root.Remove(tmp)

		return fmt.Errorf("filesystem: 替换 %q 失败: %w", name, err)
	}

	return r.syncDir(dir)
}

// writeSync 写入并落盘单个文件，失败时清理自身。
func (r *Root) writeSync(name string, data []byte) error {
	f, err := r.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		r.root.Remove(name)

		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		r.root.Remove(name)

		return err
	}
	if err := f.Close(); err != nil {
		r.root.Remove(name)

		return err
	}

	return nil
}

// MkdirTemp 在指定子目录下建立临时目录，返回相对根目录的路径。
func (r *Root) MkdirTemp(dir, pattern string) (string, error) {
	if dir != "." && dir != "" {
		if err := r.root.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("filesystem: 建立父目录 %q 失败: %w", dir, err)
		}
	}

	for range 10 {
		suffix, err := randomHex()
		if err != nil {
			return "", err
		}

		name := filepath.Join(dir, strings.ReplaceAll(pattern, "*", suffix))
		err = r.root.Mkdir(name, 0o700)
		if err == nil {
			return name, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("filesystem: 建立临时目录失败: %w", err)
		}
	}

	return "", errors.New("filesystem: 临时目录名连续重复")
}

// MkdirAll 递归建立目录。
func (r *Root) MkdirAll(name string, perm fs.FileMode) error {
	if err := r.root.MkdirAll(name, perm); err != nil {
		return fmt.Errorf("filesystem: 建立目录 %q 失败: %w", name, err)
	}

	return nil
}

// OpenFile 以指定标志打开文件，父目录不存在时建立。
func (r *Root) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	if err := r.mkdirParent(name); err != nil {
		return nil, err
	}

	f, err := r.root.OpenFile(name, flag, perm)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 打开 %q 失败: %w", name, err)
	}

	return f, nil
}

// RemoveAll 删除路径及全部子项，拒绝删除根目录；首段不存在时不做越界校验。
// agents see: .agents/memories/codes/filesystem-root.md#RemoveAll 越界校验的短路
func (r *Root) RemoveAll(name string) error {
	if clean := filepath.Clean(name); clean == "." || clean == string(filepath.Separator) {
		return errors.New("filesystem: 拒绝删除根目录")
	}
	if err := r.root.RemoveAll(name); err != nil {
		return fmt.Errorf("filesystem: 删除 %q 失败: %w", name, err)
	}

	return nil
}

// SyncDir 落盘目录项，Windows 上为空操作。
func (r *Root) SyncDir(name string) error {
	return r.syncDir(name)
}

// ReadDir 返回目录项，按文件名升序排列。
func (r *Root) ReadDir(name string) ([]fs.DirEntry, error) {
	f, err := r.root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 打开目录 %q 失败: %w", name, err)
	}
	defer f.Close()

	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 读取目录 %q 失败: %w", name, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	return entries, nil
}

// Rename 重命名路径，新旧路径均须位于根目录内。
func (r *Root) Rename(oldname, newname string) error {
	if err := r.root.Rename(oldname, newname); err != nil {
		return fmt.Errorf("filesystem: 重命名 %q 失败: %w", oldname, err)
	}

	return nil
}

// Stat 返回路径的文件信息。
func (r *Root) Stat(name string) (fs.FileInfo, error) {
	info, err := r.root.Stat(name)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 查询 %q 失败: %w", name, err)
	}

	return info, nil
}

// mkdirParent 建立目标文件的父目录，父目录为根本身时跳过。
func (r *Root) mkdirParent(name string) error {
	dir := filepath.Dir(name)
	if dir == "." || dir == string(filepath.Separator) {
		return nil
	}
	if err := r.root.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("filesystem: 建立父目录 %q 失败: %w", dir, err)
	}

	return nil
}

// tempName 生成与目标同目录的临时文件名。
func tempName(dir string) (string, error) {
	suffix, err := randomHex()
	if err != nil {
		return "", err
	}

	return filepath.Join(dir, ".lumen-"+suffix+".tmp"), nil
}

// randomHex 返回十六位十六进制随机串。
func randomHex() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("filesystem: 生成随机名失败: %w", err)
	}

	return hex.EncodeToString(buf[:]), nil
}
