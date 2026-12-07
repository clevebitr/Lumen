package log

import (
	"path/filepath"
	"strings"
	"testing"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

func TestRotateCreatesArchives(t *testing.T) {
	l, root := newTestLogger(t, Options{MaxSize: 256, Keep: 2})

	for i := range 40 {
		l.Slog().Info("填充内容", "seq", i)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	for _, name := range []string{DefaultFile, DefaultFile + ".1", DefaultFile + ".2"} {
		info, err := root.Stat(filepath.Join(filesystem.DirLog, name))
		if err != nil {
			t.Fatalf("%q 应存在: %v", name, err)
		}
		if info.Size() == 0 {
			t.Fatalf("%q 不应为空", name)
		}
	}

	if _, err := root.Stat(filepath.Join(filesystem.DirLog, DefaultFile+".3")); err == nil {
		t.Fatal("超出保留份数的归档不应存在")
	}
}

func TestRotateKeepsLatestRecords(t *testing.T) {
	l, root := newTestLogger(t, Options{MaxSize: 256, Keep: 3})

	for i := range 40 {
		l.Slog().Info("填充内容", "seq", i)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	if !strings.Contains(readLog(t, root), `"seq":39`) {
		t.Fatal("当前文件应包含最后一条记录")
	}
}

func TestAppendsExistingContent(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	name := filepath.Join(filesystem.DirLog, DefaultFile)
	if err := root.WriteFile(name, []byte("previous\n"), 0o644); err != nil {
		t.Fatalf("预置内容失败: %v", err)
	}

	l, err := New(root, Options{})
	if err != nil {
		t.Fatalf("New 失败: %v", err)
	}
	l.Slog().Info("新增")
	if err := l.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	content := readLog(t, root)
	if !strings.HasPrefix(content, "previous\n") {
		t.Fatalf("既有内容应被保留: %q", content)
	}
}

func TestRotatingWriterReopensAfterClose(t *testing.T) {
	l, root := newTestLogger(t, Options{MaxSize: 256, Keep: 1})

	for i := range 20 {
		l.Slog().Info("第一批", "seq", i)
	}

	if err := l.file.Close(); err != nil {
		t.Fatalf("关闭底层文件失败: %v", err)
	}

	l.Slog().Info("第二批")
	if err := l.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	if !strings.Contains(readLog(t, root), "第二批") {
		t.Fatal("句柄关闭后应能重新打开并写入")
	}
}

func TestRotateWithKeepOne(t *testing.T) {
	l, root := newTestLogger(t, Options{MaxSize: 200, Keep: 1})

	for i := range 30 {
		l.Slog().Info("填充内容", "seq", i)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	if _, err := root.Stat(filepath.Join(filesystem.DirLog, DefaultFile+".1")); err != nil {
		t.Fatalf(".1 应存在: %v", err)
	}
	if _, err := root.Stat(filepath.Join(filesystem.DirLog, DefaultFile+".2")); err == nil {
		t.Fatal("保留 1 份时不应出现 .2")
	}
}
