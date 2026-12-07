package log

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

func newTestLogger(t *testing.T, opts Options) (*Logger, *filesystem.Root) {
	t.Helper()

	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	t.Cleanup(func() { root.Close() })

	l, err := New(root, opts)
	if err != nil {
		t.Fatalf("New 失败: %v", err)
	}
	t.Cleanup(func() { l.Close() })

	return l, root
}

func readLog(t *testing.T, root *filesystem.Root) string {
	t.Helper()

	data, err := root.ReadFile(filepath.Join(filesystem.DirLog, DefaultFile))
	if err != nil {
		t.Fatalf("读取日志失败: %v", err)
	}

	return string(data)
}

func TestNewRejectsNilRoot(t *testing.T) {
	if _, err := New(nil, Options{}); err == nil {
		t.Fatal("空根目录应被拒绝")
	}
}

func TestFileReceivesJSONLine(t *testing.T) {
	l, root := newTestLogger(t, Options{})

	l.Slog().Info("内核启动", "abi", 3)

	lines := strings.Split(strings.TrimRight(readLog(t, root), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("应有 1 行，得到 %d 行", len(lines))
	}

	var entry struct {
		Time  string `json:"time"`
		Level string `json:"level"`
		Msg   string `json:"msg"`
		ABI   int    `json:"abi"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("日志应为合法 JSON: %v，原文 %q", err, lines[0])
	}
	if entry.Level != "INFO" || entry.Msg != "内核启动" || entry.ABI != 3 {
		t.Fatalf("字段不符: %+v", entry)
	}
	if !strings.HasSuffix(entry.Time, "Z") {
		t.Fatalf("时间应为 UTC，得到 %q", entry.Time)
	}
}

func TestLevelFiltering(t *testing.T) {
	l, root := newTestLogger(t, Options{Level: slog.LevelWarn})

	l.Slog().Debug("不可见")
	l.Slog().Info("不可见")
	l.Slog().Warn("可见")

	content := readLog(t, root)
	if strings.Contains(content, "不可见") {
		t.Fatalf("低于级别的记录不应写入: %q", content)
	}
	if !strings.Contains(content, "可见") {
		t.Fatalf("应写入 Warn 记录: %q", content)
	}
}

func TestSinkReceivesRenderedLine(t *testing.T) {
	var (
		mu     sync.Mutex
		lines  []string
		levels []slog.Level
	)
	sink := func(level slog.Level, line string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, line)
		levels = append(levels, level)
	}

	l, _ := newTestLogger(t, Options{Sink: sink})
	l.Slog().Warn("线路失效", "site", "a")

	if len(lines) != 1 {
		t.Fatalf("回调应收到 1 条，得到 %d 条", len(lines))
	}
	if levels[0] != slog.LevelWarn {
		t.Fatalf("级别 = %v，期望 Warn", levels[0])
	}
	if !strings.Contains(lines[0], "线路失效") || !strings.Contains(lines[0], "site=a") {
		t.Fatalf("文本行不符: %q", lines[0])
	}
	if strings.HasSuffix(lines[0], "\n") {
		t.Fatalf("行尾不应保留换行: %q", lines[0])
	}
}

func TestSinkRespectsLevelAndAttrs(t *testing.T) {
	var (
		mu    sync.Mutex
		lines []string
	)
	sink := func(_ slog.Level, line string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, line)
	}

	l, _ := newTestLogger(t, Options{Level: slog.LevelWarn, Sink: sink})
	child := l.Slog().With("site", "a")

	child.Debug("不可见")
	child.Error("可见")

	if len(lines) != 1 {
		t.Fatalf("回调应收到 1 条，得到 %d 条: %v", len(lines), lines)
	}
	if !strings.Contains(lines[0], "site=a") {
		t.Fatalf("子 logger 的属性应带到回调: %q", lines[0])
	}
}

func TestNormalizeFillsDefaults(t *testing.T) {
	got := normalize(Options{})
	if got.MaxSize != DefaultMaxSize || got.Keep != DefaultKeep {
		t.Fatalf("默认值不符: %+v", got)
	}

	custom := normalize(Options{MaxSize: 1024, Keep: 1})
	if custom.MaxSize != 1024 || custom.Keep != 1 {
		t.Fatalf("显式值被覆盖: %+v", custom)
	}
}

func TestCloseThenWriteDoesNotPanic(t *testing.T) {
	l, _ := newTestLogger(t, Options{})

	if err := l.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	l.Slog().Info("关闭后写入")
}

func TestMissingFileDirectoryIsCreated(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	if err := root.RemoveAll(filesystem.DirLog); err != nil {
		t.Fatalf("清理日志目录失败: %v", err)
	}

	l, err := New(root, Options{})
	if err != nil {
		t.Fatalf("New 应在目录缺失时自行建立: %v", err)
	}
	defer l.Close()

	l.Slog().Info("写入")
	if !strings.Contains(readLog(t, root), "写入") {
		t.Fatal("日志未写入")
	}
}

func TestLevelMethodsWriteExpectedLevel(t *testing.T) {
	l, root := newTestLogger(t, Options{})

	l.Debug("调试")
	l.Info("信息")
	l.Warn("警告")
	l.Error("错误")
	l.Log(slog.LevelError+4, "致命")

	lines := strings.Split(strings.TrimRight(readLog(t, root), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("应有 4 行（Debug 被过滤），得到 %d 行: %v", len(lines), lines)
	}

	want := []string{"INFO", "WARN", "ERROR", "ERROR+4"}
	for i, line := range lines {
		var entry struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("第 %d 行非法 JSON: %v", i, err)
		}
		if entry.Level != want[i] {
			t.Fatalf("第 %d 行级别 = %q，期望 %q", i, entry.Level, want[i])
		}
	}
}

func TestWithDerivesChildSharingFile(t *testing.T) {
	l, root := newTestLogger(t, Options{})

	child := l.With("site", "a")
	child.Warn("子 logger")
	l.Info("父 logger")

	content := readLog(t, root)
	if !strings.Contains(content, `"site":"a"`) {
		t.Fatalf("子 logger 属性未写入: %q", content)
	}
	if !strings.Contains(content, "父 logger") {
		t.Fatalf("父子 logger 应共用同一文件: %q", content)
	}
}

func TestWithGroupNestsAttrs(t *testing.T) {
	l, root := newTestLogger(t, Options{})

	l.WithGroup("net").Info("分组", "host", "example")

	if !strings.Contains(readLog(t, root), `"net":{"host":"example"}`) {
		t.Fatalf("分组属性不符: %q", readLog(t, root))
	}
}

func TestEnabledReflectsLevel(t *testing.T) {
	l, _ := newTestLogger(t, Options{Level: slog.LevelWarn})

	if l.Enabled(slog.LevelInfo) {
		t.Fatal("Info 低于配置级别，Enabled 应为 false")
	}
	if !l.Enabled(slog.LevelError) {
		t.Fatal("Error 应可达")
	}
}
