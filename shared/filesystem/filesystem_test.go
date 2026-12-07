package filesystem

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestRoot(t *testing.T) *Root {
	t.Helper()

	r, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New 失败: %v", err)
	}

	return r
}

func TestNewRejectsRelative(t *testing.T) {
	if _, err := New("relative/dir"); err == nil {
		t.Fatal("相对路径应被拒绝")
	}
}

func TestNewRejectsEmpty(t *testing.T) {
	if _, err := New(""); err == nil {
		t.Fatal("空路径应被拒绝")
	}
}

func TestNewCreatesLayout(t *testing.T) {
	r := newTestRoot(t)

	for _, dir := range layout {
		if _, err := os.Stat(filepath.Join(r.Root(), dir)); err != nil {
			t.Errorf("标准子目录 %q 未建立: %v", dir, err)
		}
	}
}

func TestPathJoinsParts(t *testing.T) {
	r := newTestRoot(t)

	got, err := r.Path(DirRules, "site", "a.js")
	if err != nil {
		t.Fatalf("Path 失败: %v", err)
	}

	want := filepath.Join(r.Root(), DirRules, "site", "a.js")
	if got != want {
		t.Fatalf("Path = %q，期望 %q", got, want)
	}
}

func TestPathRejectsEscape(t *testing.T) {
	r := newTestRoot(t)

	cases := []string{
		"../outside",
		"a/../../outside",
		string(filepath.Separator) + "etc",
	}
	for _, name := range cases {
		if _, err := r.Path(name); err == nil {
			t.Errorf("越界路径 %q 应被拒绝", name)
		}
	}
}

func TestPathAcceptsDotSegment(t *testing.T) {
	r := newTestRoot(t)

	got, err := r.Path("a/./b")
	if err != nil {
		t.Fatalf("Path 失败: %v", err)
	}
	if got != filepath.Join(r.Root(), "a", "b") {
		t.Fatalf("Path = %q，期望已折叠的点段", got)
	}
}

func TestAtomicWriteAndRead(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(DirTemp, "nested", "payload.txt")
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

	info, err := r.Stat(name)
	if err != nil {
		t.Fatalf("Stat 失败: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("权限 = %o，期望 644", perm)
	}
}

func TestAtomicWriteReplacesLongerContent(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(DirTemp, "payload.txt")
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

	dir := filepath.Join(r.Root(), DirTemp)
	if err := r.AtomicWrite(filepath.Join(DirTemp, "payload.txt"), []byte("x")); err != nil {
		t.Fatalf("AtomicWrite 失败: %v", err)
	}

	entries, err := os.ReadDir(dir)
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

	if _, err := r.ReadFile(filepath.Join(DirRules, "absent.js")); err == nil {
		t.Fatal("读取不存在的文件应返回错误")
	}
}

func TestSubScopesRoot(t *testing.T) {
	r := newTestRoot(t)

	sub, err := r.Sub(DirDB)
	if err != nil {
		t.Fatalf("Sub 失败: %v", err)
	}

	want := filepath.Join(r.Root(), DirDB)
	if sub.Root() != want {
		t.Fatalf("子视图根目录 = %q，期望 %q", sub.Root(), want)
	}

	if _, err := sub.Path("../escaped"); err == nil {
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

	rel, err := r.MkdirTemp(DirTemp, "stage-*")
	if err != nil {
		t.Fatalf("MkdirTemp 失败: %v", err)
	}
	if filepath.IsAbs(rel) {
		t.Fatalf("应返回相对路径，得到 %q", rel)
	}

	// 相对路径可直接回到本包方法，验证两者约定一致。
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

	target := filepath.Join(DirRules, "site")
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

func TestPathRequiresParts(t *testing.T) {
	r := newTestRoot(t)

	if _, err := r.Path(); err == nil {
		t.Fatal("未给出片段时应返回错误")
	}
}

func TestWriteFileCreatesParents(t *testing.T) {
	r := newTestRoot(t)

	name := filepath.Join(DirDB, "deep", "nested", "settings.json")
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

	name := filepath.Join(DirLog, "kernel.log")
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

	if err := r.MkdirAll(filepath.Join(DirRules, "a", "b"), 0o755); err != nil {
		t.Fatalf("MkdirAll 失败: %v", err)
	}

	info, err := r.Stat(filepath.Join(DirRules, "a", "b"))
	if err != nil {
		t.Fatalf("Stat 失败: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("应建立目录")
	}
}
