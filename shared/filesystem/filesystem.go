// Package filesystem 提供内核与导出层共用的本地文件访问。
//
// 本包只认一个由宿主注入的根目录，不推导平台默认路径：Android 的应用私有目录
// 与桌面的数据目录分属不同获取途径，交由上层决定后传入。
//
// 对外方法一律接受相对根目录的路径。绝对路径与越出根目录的相对路径均被拒绝，
// 因为规则包来自外部来源，未经限制即可写到根目录之外。
package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// 根目录下的标准子目录。各类文件按用途分区，便于整体清理与容量统计。
const (
	// DirRules 存放规则脚本缓存。
	DirRules = "rules"
	// DirTemp 存放临时文件，可在启动时整体清理。
	DirTemp = "tmp"
	// DirLog 存放日志文件。
	DirLog = "log"
	// DirDB 存放本地持久化数据。
	DirDB = "db"
)

// layout 为 New 时预先建立的子目录，使首次写入无需再补建。
var layout = []string{DirRules, DirTemp, DirLog, DirDB}

// Root 表示受限的目录访问视图，所有路径解析均不得越过其根目录。
type Root struct {
	root string
}

// New 校验并建立根目录及其标准子目录。
//
// 根目录必须是绝对路径，相对路径会随进程工作目录漂移，故直接拒绝。
func New(root string) (*Root, error) {
	if root == "" {
		return nil, errors.New("filesystem: 根目录为空")
	}
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("filesystem: 根目录须为绝对路径，得到 %q", root)
	}

	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("filesystem: 建立根目录 %q 失败: %w", root, err)
	}

	r := &Root{root: root}
	for _, dir := range layout {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			return nil, fmt.Errorf("filesystem: 建立子目录 %q 失败: %w", dir, err)
		}
	}

	return r, nil
}

// Root 返回根目录的绝对路径。
func (r *Root) Root() string {
	return r.root
}

// Sub 返回限定在子目录内的视图，子目录不存在时建立。
//
// 供日志与持久化等模块各自持有作用域，避免它们拼出根目录之外的路径。
func (r *Root) Sub(name string) (*Root, error) {
	full, err := r.resolve(name)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		return nil, fmt.Errorf("filesystem: 建立子目录 %q 失败: %w", name, err)
	}

	return &Root{root: full}, nil
}

// Path 将路径片段拼接为绝对路径，并校验未越界。
func (r *Root) Path(parts ...string) (string, error) {
	if len(parts) == 0 {
		return "", errors.New("filesystem: 未给出路径片段")
	}

	return r.resolve(filepath.Join(parts...))
}

// resolve 将相对路径解析为绝对路径。
//
// 拼接后仍做归属校验，因为 filepath.Join 会折叠 ".."，片段本身合法不代表结果合法。
func (r *Root) resolve(rel string) (string, error) {
	if rel == "" || rel == "." {
		return r.root, nil
	}
	if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", fmt.Errorf("filesystem: 不接受绝对路径 %q", rel)
	}

	full := filepath.Join(r.root, rel)
	if !within(r.root, full) {
		return "", fmt.Errorf("filesystem: 路径 %q 越出根目录", rel)
	}

	return full, nil
}

// within 判断 full 是否位于 root 之内或与之相等。
func within(root, full string) bool {
	if full == root {
		return true
	}

	return strings.HasPrefix(full, root+string(os.PathSeparator))
}

// ReadFile 读取整个文件。
func (r *Root) ReadFile(name string) ([]byte, error) {
	full, err := r.Path(name)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 读取 %q 失败: %w", name, err)
	}

	return data, nil
}

// WriteFile 直接写入文件，父目录不存在时建立。
//
// 该写入在崩溃或断电时可能留下半截内容，缓存类写入应改用 AtomicWrite。
func (r *Root) WriteFile(name string, data []byte, perm fs.FileMode) error {
	full, err := r.Path(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Errorf("filesystem: 建立父目录 %q 失败: %w", name, err)
	}
	if err := os.WriteFile(full, data, perm); err != nil {
		return fmt.Errorf("filesystem: 写入 %q 失败: %w", name, err)
	}

	return nil
}

// AtomicWrite 以「临时文件、落盘、重命名」的顺序写入，读者不会读到半截内容。
//
// 临时文件与目标文件同目录，保证重命名在同一文件系统内完成；失败时清理临时文件。
func (r *Root) AtomicWrite(name string, data []byte) error {
	full, err := r.Path(name)
	if err != nil {
		return err
	}

	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("filesystem: 建立父目录 %q 失败: %w", name, err)
	}

	tmpName, err := writeTemp(dir, data)
	if err != nil {
		return fmt.Errorf("filesystem: 写入 %q 失败: %w", name, err)
	}
	if err := os.Rename(tmpName, full); err != nil {
		os.Remove(tmpName)

		return fmt.Errorf("filesystem: 替换 %q 失败: %w", name, err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("filesystem: 落盘目录 %q 失败: %w", dir, err)
	}

	return nil
}

// writeTemp 在目标目录内写入临时文件并落盘，返回其路径。
func writeTemp(dir string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".lumen-*.tmp")
	if err != nil {
		return "", err
	}

	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)

		return "", err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)

		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)

		return "", err
	}

	// CreateTemp 固定以 0600 建立，规则脚本需被同进程外的读取方访问，故放宽。
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)

		return "", err
	}

	return name, nil
}

// syncDir 落盘目录项，使重命名在掉电后仍可见。
//
// 部分文件系统不支持对目录 fsync，此类情形视作已完成，由调用方按需记录。
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()

	return f.Sync()
}

// MkdirTemp 在指定子目录下建立临时目录，返回相对根目录的路径。
//
// 返回相对路径而非绝对路径，调用方无需再自行裁剪根目录。
func (r *Root) MkdirTemp(dir, pattern string) (string, error) {
	base, err := r.Path(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", fmt.Errorf("filesystem: 建立父目录 %q 失败: %w", dir, err)
	}

	full, err := os.MkdirTemp(base, pattern)
	if err != nil {
		return "", fmt.Errorf("filesystem: 建立临时目录失败: %w", err)
	}

	rel, err := filepath.Rel(r.root, full)
	if err != nil {
		os.RemoveAll(full)

		return "", fmt.Errorf("filesystem: 解析临时目录路径失败: %w", err)
	}

	return rel, nil
}

// MkdirAll 递归建立目录。
func (r *Root) MkdirAll(name string, perm fs.FileMode) error {
	full, err := r.Path(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(full, perm); err != nil {
		return fmt.Errorf("filesystem: 建立目录 %q 失败: %w", name, err)
	}

	return nil
}

// OpenFile 以指定标志打开文件，父目录不存在时建立。
func (r *Root) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	full, err := r.Path(name)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, fmt.Errorf("filesystem: 建立父目录 %q 失败: %w", name, err)
	}

	f, err := os.OpenFile(full, flag, perm)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 打开 %q 失败: %w", name, err)
	}

	return f, nil
}

// RemoveAll 删除路径及其全部子项。
func (r *Root) RemoveAll(name string) error {
	full, err := r.Path(name)
	if err != nil {
		return err
	}
	if full == r.root {
		return errors.New("filesystem: 拒绝删除根目录")
	}
	if err := os.RemoveAll(full); err != nil {
		return fmt.Errorf("filesystem: 删除 %q 失败: %w", name, err)
	}

	return nil
}

// Stat 返回路径的文件信息。
func (r *Root) Stat(name string) (fs.FileInfo, error) {
	full, err := r.Path(name)
	if err != nil {
		return nil, err
	}

	info, err := os.Stat(full)
	if err != nil {
		return nil, fmt.Errorf("filesystem: 查询 %q 失败: %w", name, err)
	}

	return info, nil
}
