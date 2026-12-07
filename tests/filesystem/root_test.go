package filesystem_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

func newTestRoot(t *testing.T) *filesystem.Root {
	t.Helper()

	r, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("New 失败: %v", err)
	}
	t.Cleanup(func() { r.Close() })

	return r
}

func TestNewRejectsRelative(t *testing.T) {
	if _, err := filesystem.New("relative/dir"); err == nil {
		t.Fatal("相对路径应被拒绝")
	}
}

func TestNewRejectsEmpty(t *testing.T) {
	if _, err := filesystem.New(""); err == nil {
		t.Fatal("空路径应被拒绝")
	}
}

func TestNewCreatesLayout(t *testing.T) {
	r := newTestRoot(t)

	dirs := []string{
		filesystem.DirRules,
		filesystem.DirTemp,
		filesystem.DirLog,
		filesystem.DirDB,
	}
	for _, dir := range dirs {
		info, err := r.Stat(dir)
		if err != nil {
			t.Errorf("标准子目录 %q 未建立: %v", dir, err)
			continue
		}
		if !info.IsDir() {
			t.Errorf("%q 应为目录", dir)
		}
	}
}

func TestNameMatchesInjectedRoot(t *testing.T) {
	root := t.TempDir()

	r, err := filesystem.New(root)
	if err != nil {
		t.Fatalf("New 失败: %v", err)
	}
	defer r.Close()

	if r.Name() != filepath.Clean(root) {
		t.Fatalf("Name = %q，期望 %q", r.Name(), root)
	}
}

func TestPathIsDisplayOnly(t *testing.T) {
	r := newTestRoot(t)

	got := r.Path(filesystem.DirRules, "site", "a.js")
	want := filepath.Join(r.Name(), filesystem.DirRules, "site", "a.js")
	if got != want {
		t.Fatalf("Path = %q，期望 %q", got, want)
	}
}

func TestMethodsRejectEscape(t *testing.T) {
	r := newTestRoot(t)

	// 越界校验需先解析到存在的中间分量，否则 RemoveAll 会当作不存在而返回 nil。
	if err := r.MkdirAll("a", 0o755); err != nil {
		t.Fatalf("MkdirAll 失败: %v", err)
	}

	cases := []struct {
		name string
		call func(name string) error
	}{
		{"read", func(name string) error { _, err := r.ReadFile(name); return err }},
		{"write", func(name string) error { return r.WriteFile(name, []byte("x"), 0o644) }},
		{"atomic", func(name string) error { return r.AtomicWrite(name, []byte("x")) }},
		{"stat", func(name string) error { _, err := r.Stat(name); return err }},
		{"remove", r.RemoveAll},
		{"rename", func(name string) error { return r.Rename("a", name) }},
	}

	for _, c := range cases {
		for _, name := range []string{"../escaped", "a/../../escaped"} {
			if err := c.call(name); err == nil {
				t.Errorf("%s(%q) 应被拒绝", c.name, name)
			}
		}
	}
}

func TestRemoveAllSkipsEscapeCheckOnMissing(t *testing.T) {
	r := newTestRoot(t)

	outside := filepath.Join(filepath.Dir(r.Name()), "escaped.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatalf("准备外部文件失败: %v", err)
	}
	t.Cleanup(func() { os.Remove(outside) })

	if err := r.RemoveAll("nope/../" + filepath.Base(outside)); err != nil {
		t.Logf("首段不存在时返回 %v", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("根目录外的文件不应被删除: %v", err)
	}
}

func TestMethodsRejectAbsolutePath(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(string(filepath.Separator), "tmp", "lumen-abs")
	if err := r.WriteFile(name, []byte("x"), 0o644); err == nil {
		t.Fatal("绝对路径应被拒绝")
	}
}

func TestMethodsRejectSymlinkEscape(t *testing.T) {
	r := newTestRoot(t)

	outside := t.TempDir()
	link := filepath.Join(r.Name(), filesystem.DirRules, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前环境不支持符号链接: %v", err)
	}

	if err := r.WriteFile(filepath.Join(filesystem.DirRules, "link", "escaped.txt"), []byte("x"), 0o644); err == nil {
		t.Fatal("经由符号链接写到根目录外应被拒绝")
	}
	if _, err := os.Stat(filepath.Join(outside, "escaped.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("根目录外不应产生文件，得到 err = %v", err)
	}
}

func TestAtomicWriteAndRead(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(filesystem.DirTemp, "nested", "payload.txt")
	if err := r.AtomicWrite(name, []byte("first")); err != nil {
		t.Fatalf("AtomicWrite 失败: %v", err)
	}

	got, err := r.ReadFile(name)
	if err != nil {
		t.Fatalf("ReadFile 失败: %v", err)
	}
	if string(got) != "first" {
		t.Fatalf("内容 = %q，期望 %q", got, "first")
	}
}

func TestAtomicWriteReplacesLongerContent(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(filesystem.DirTemp, "payload.txt")
	if err := r.AtomicWrite(name, []byte("0123456789")); err != nil {
		t.Fatalf("首次写入失败: %v", err)
	}
	if err := r.AtomicWrite(name, []byte("short")); err != nil {
		t.Fatalf("覆盖写入失败: %v", err)
	}

	got, err := r.ReadFile(name)
	if err != nil {
		t.Fatalf("ReadFile 失败: %v", err)
	}
	if string(got) != "short" {
		t.Fatalf("内容 = %q，期望覆盖后的 %q", got, "short")
	}
}

func TestAtomicWriteLeavesNoTempFile(t *testing.T) {
	r := newTestRoot(t)

	if err := r.AtomicWrite(filepath.Join(filesystem.DirTemp, "payload.txt"), []byte("x")); err != nil {
		t.Fatalf("AtomicWrite 失败: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(r.Name(), filesystem.DirTemp))
	if err != nil {
		t.Fatalf("读取目录失败: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".lumen-") {
			t.Fatalf("残留临时文件 %q", entry.Name())
		}
	}
}

func TestReadFileMissing(t *testing.T) {
	r := newTestRoot(t)

	if _, err := r.ReadFile(filepath.Join(filesystem.DirRules, "absent.js")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("应返回不存在错误，得到 %v", err)
	}
}

func TestSubScopesRoot(t *testing.T) {
	r := newTestRoot(t)

	sub, err := r.Sub(filesystem.DirDB)
	if err != nil {
		t.Fatalf("Sub 失败: %v", err)
	}
	defer sub.Close()

	want := filepath.Join(r.Name(), filesystem.DirDB)
	if sub.Name() != want {
		t.Fatalf("子视图名 = %q，期望 %q", sub.Name(), want)
	}

	if _, err := sub.ReadFile("../escaped"); err == nil {
		t.Fatal("子视图内越界路径应被拒绝")
	}

	if err := sub.WriteFile("settings.json", []byte("{}"), 0o644); err != nil {
		t.Fatalf("子视图写入失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(want, "settings.json")); err != nil {
		t.Fatalf("子视图文件未落在预期位置: %v", err)
	}
}

func TestMkdirTempReturnsRelativePath(t *testing.T) {
	r := newTestRoot(t)

	rel, err := r.MkdirTemp(filesystem.DirTemp, "stage-*")
	if err != nil {
		t.Fatalf("MkdirTemp 失败: %v", err)
	}
	if filepath.IsAbs(rel) {
		t.Fatalf("应返回相对路径，得到 %q", rel)
	}
	if !strings.HasPrefix(filepath.Base(rel), "stage-") {
		t.Fatalf("目录名应保留模式前缀，得到 %q", rel)
	}

	if err := r.AtomicWrite(filepath.Join(rel, "file.txt"), []byte("x")); err != nil {
		t.Fatalf("在临时目录内写入失败: %v", err)
	}
}

func TestRemoveAllRejectsRoot(t *testing.T) {
	r := newTestRoot(t)

	if err := r.RemoveAll("."); err == nil {
		t.Fatal("删除根目录应被拒绝")
	}
}

func TestRemoveAllRemovesTree(t *testing.T) {
	r := newTestRoot(t)

	target := filepath.Join(filesystem.DirRules, "site")
	if err := r.AtomicWrite(filepath.Join(target, "a.js"), []byte("x")); err != nil {
		t.Fatalf("AtomicWrite 失败: %v", err)
	}
	if err := r.RemoveAll(target); err != nil {
		t.Fatalf("RemoveAll 失败: %v", err)
	}

	if _, err := r.Stat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("目录应已删除，得到 err = %v", err)
	}
}

func TestWriteFileCreatesParents(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(filesystem.DirDB, "deep", "nested", "settings.json")
	if err := r.WriteFile(name, []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatalf("WriteFile 失败: %v", err)
	}

	got, err := r.ReadFile(name)
	if err != nil {
		t.Fatalf("ReadFile 失败: %v", err)
	}
	if string(got) != `{"a":1}` {
		t.Fatalf("内容 = %q", got)
	}
}

func TestOpenFileAppends(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(filesystem.DirLog, "kernel.log")
	for _, line := range []string{"first\n", "second\n"} {
		f, err := r.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatalf("OpenFile 失败: %v", err)
		}
		if _, err := f.WriteString(line); err != nil {
			f.Close()
			t.Fatalf("写入失败: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("关闭失败: %v", err)
		}
	}

	got, err := r.ReadFile(name)
	if err != nil {
		t.Fatalf("ReadFile 失败: %v", err)
	}
	if string(got) != "first\nsecond\n" {
		t.Fatalf("内容 = %q，期望两次追加的结果", got)
	}
}

func TestMkdirAllCreatesNested(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(filesystem.DirRules, "a", "b")
	if err := r.MkdirAll(name, 0o755); err != nil {
		t.Fatalf("MkdirAll 失败: %v", err)
	}

	info, err := r.Stat(name)
	if err != nil {
		t.Fatalf("Stat 失败: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("应建立目录")
	}
}

func TestRenameWithinRoot(t *testing.T) {
	r := newTestRoot(t)

	if err := r.AtomicWrite(filepath.Join(filesystem.DirTemp, "a.txt"), []byte("x")); err != nil {
		t.Fatalf("AtomicWrite 失败: %v", err)
	}
	if err := r.Rename(filepath.Join(filesystem.DirTemp, "a.txt"), filepath.Join(filesystem.DirTemp, "b.txt")); err != nil {
		t.Fatalf("Rename 失败: %v", err)
	}

	if _, err := r.Stat(filepath.Join(filesystem.DirTemp, "b.txt")); err != nil {
		t.Fatalf("新路径应存在: %v", err)
	}
}

func TestCloseReleasesHandle(t *testing.T) {
	r := newTestRoot(t)

	if err := r.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}
}

func TestReadDirSortedByName(t *testing.T) {
	r := newTestRoot(t)

	for _, name := range []string{"c.txt", "a.txt", "b.txt"} {
		if err := r.AtomicWrite(filepath.Join(filesystem.DirTemp, name), []byte("x")); err != nil {
			t.Fatalf("AtomicWrite 失败: %v", err)
		}
	}

	entries, err := r.ReadDir(filesystem.DirTemp)
	if err != nil {
		t.Fatalf("ReadDir 失败: %v", err)
	}

	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	want := []string{"a.txt", "b.txt", "c.txt"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ReadDir = %v，期望按名称升序 %v", got, want)
	}
}

func TestReadDirMissing(t *testing.T) {
	r := newTestRoot(t)

	if _, err := r.ReadDir("absent"); err == nil {
		t.Fatal("读取不存在的目录应返回错误")
	}
}
