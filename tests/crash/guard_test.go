package crash_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"org.dpdns.clevebitr/lumen/shared/crash"
	"org.dpdns.clevebitr/lumen/shared/filesystem"
	"org.dpdns.clevebitr/lumen/shared/log"
)

func newGuard(t *testing.T, opts crash.Options) (*crash.Guard, *filesystem.Root, *log.Logger) {
	t.Helper()

	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	t.Cleanup(func() { root.Close() })

	logger, err := log.New(root, log.Options{})
	if err != nil {
		t.Fatalf("log.New 失败: %v", err)
	}
	t.Cleanup(func() { logger.Close() })

	g, err := crash.New(logger, root, opts)
	if err != nil {
		t.Fatalf("crash.New 失败: %v", err)
	}

	return g, root, logger
}

func listCrashFiles(t *testing.T, root *filesystem.Root) []string {
	t.Helper()

	entries, err := root.ReadDir(filesystem.DirLog)
	if err != nil {
		t.Fatalf("读取日志目录失败: %v", err)
	}

	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "crash-") {
			names = append(names, entry.Name())
		}
	}

	return names
}

func TestNewRejectsNilLogger(t *testing.T) {
	if _, err := crash.New(nil, nil, crash.Options{}); err == nil {
		t.Fatal("空记录器应被拒绝")
	}
}

func TestCallReturnsPanicAsError(t *testing.T) {
	g, root, _ := newGuard(t, crash.Options{})

	out, err := g.Call(func() (string, error) {
		panic("解析失败")
	})
	if err == nil {
		t.Fatal("panic 应转为错误")
	}
	if out != "" {
		t.Fatalf("panic 后不应有输出，得到 %q", out)
	}

	var failure *crash.Error
	if !errors.As(err, &failure) {
		t.Fatalf("错误应为 *crash.Error，得到 %T", err)
	}
	if failure.Error() != "panic: 解析失败" {
		t.Fatalf("错误文本 = %q", failure.Error())
	}
	if len(failure.Stack) == 0 {
		t.Fatal("应捕获调用栈")
	}

	files := listCrashFiles(t, root)
	if len(files) != 1 {
		t.Fatalf("应写入 1 份崩溃文件，得到 %v", files)
	}
}

func TestCallPassesThroughSuccess(t *testing.T) {
	g, _, _ := newGuard(t, crash.Options{})

	out, err := g.Call(func() (string, error) { return "ok", nil })
	if err != nil || out != "ok" {
		t.Fatalf("正常返回被改动: out=%q err=%v", out, err)
	}
}

func TestCallPassesThroughError(t *testing.T) {
	g, _, _ := newGuard(t, crash.Options{})

	sentinel := errors.New("网络超时")
	_, err := g.Call(func() (string, error) { return "", sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("普通错误应原样返回，得到 %v", err)
	}
}

func TestUnwrapPreservesSentinel(t *testing.T) {
	g, _, _ := newGuard(t, crash.Options{})

	sentinel := errors.New("线路失效")
	_, err := g.Call(func() (string, error) { panic(sentinel) })
	if !errors.Is(err, sentinel) {
		t.Fatalf("panic 的 error 值应可被 errors.Is 认出，得到 %v", err)
	}
}

func TestRunSwallowsPanic(t *testing.T) {
	g, root, _ := newGuard(t, crash.Options{})

	g.Run(func() { panic("子任务失败") })

	if len(listCrashFiles(t, root)) != 1 {
		t.Fatal("Run 应记录崩溃文件")
	}
}

func TestRecoverWritesErrorPointer(t *testing.T) {
	g, _, _ := newGuard(t, crash.Options{})

	run := func() (err error) {
		defer g.Recover(&err)
		panic("自定义 defer")
	}
	if err := run(); err == nil {
		t.Fatal("Recover 应写入错误")
	}
}

func TestRecoverIgnoresNormalReturn(t *testing.T) {
	g, root, _ := newGuard(t, crash.Options{})

	run := func() (err error) {
		defer g.Recover(&err)

		return nil
	}
	if err := run(); err != nil {
		t.Fatalf("无 panic 时不应产生错误: %v", err)
	}
	if len(listCrashFiles(t, root)) != 0 {
		t.Fatal("无 panic 时不应写崩溃文件")
	}
}

func TestCaptureLogsAndPersists(t *testing.T) {
	g, root, _ := newGuard(t, crash.Options{})

	if err := g.Capture("手工捕获"); err == nil {
		t.Fatal("Capture 应返回错误")
	}

	data, err := root.ReadFile(filepath.Join(filesystem.DirLog, log.DefaultFile))
	if err != nil {
		t.Fatalf("读取日志失败: %v", err)
	}
	if !strings.Contains(string(data), "内核 panic") {
		t.Fatalf("日志应包含 panic 记录: %q", data)
	}

	files := listCrashFiles(t, root)
	if len(files) != 1 {
		t.Fatalf("应写入崩溃文件，得到 %v", files)
	}
}

func TestCrashFileContent(t *testing.T) {
	g, root, _ := newGuard(t, crash.Options{})

	if err := g.Capture("崩溃内容"); err == nil {
		t.Fatal("Capture 应返回错误")
	}

	files := listCrashFiles(t, root)
	if len(files) != 1 {
		t.Fatalf("应写入 1 份崩溃文件，得到 %v", files)
	}

	data, err := root.ReadFile(filepath.Join(filesystem.DirLog, files[0]))
	if err != nil {
		t.Fatalf("读取崩溃文件失败: %v", err)
	}
	content := string(data)
	for _, want := range []string{"time: ", "panic: panic: 崩溃内容", "stack:"} {
		if !strings.Contains(content, want) {
			t.Fatalf("崩溃文件缺少 %q: %q", want, content)
		}
	}
	if strings.Contains(content, "\r\n") {
		t.Fatal("崩溃文件不应使用 CRLF 换行")
	}
}

func TestCrashFileNameAvoidsReservedChars(t *testing.T) {
	g, root, _ := newGuard(t, crash.Options{})

	if err := g.Capture("命名检查"); err == nil {
		t.Fatal("Capture 应返回错误")
	}

	files := listCrashFiles(t, root)
	if len(files) != 1 {
		t.Fatalf("应写入 1 份崩溃文件，得到 %v", files)
	}
	if strings.ContainsAny(files[0], `:*?"<>|`) {
		t.Fatalf("文件名含 Windows 保留字符: %q", files[0])
	}
	if !strings.HasSuffix(files[0], ".log") {
		t.Fatalf("文件名后缀不符: %q", files[0])
	}
}

func TestPruneKeepsNewest(t *testing.T) {
	g, root, _ := newGuard(t, crash.Options{Keep: 3})

	for i := range 5 {
		if err := g.Capture(i); err == nil {
			t.Fatal("Capture 应返回错误")
		}
		// 保证文件名的时间戳单调递增，避免同一毫秒内覆盖。
		time.Sleep(2 * time.Millisecond)
	}

	files := listCrashFiles(t, root)
	if len(files) != 3 {
		t.Fatalf("应保留 3 份，得到 %d 份: %v", len(files), files)
	}
	for i := 1; i < len(files); i++ {
		if files[i-1] >= files[i] {
			t.Fatalf("保留的文件应按名称升序: %v", files)
		}
	}
}

func TestPersistSkippedWithoutRoot(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	logger, err := log.New(root, log.Options{})
	if err != nil {
		t.Fatalf("log.New 失败: %v", err)
	}
	defer logger.Close()

	g, err := crash.New(logger, nil, crash.Options{})
	if err != nil {
		t.Fatalf("crash.New 失败: %v", err)
	}
	if err := g.Capture("无根目录"); err == nil {
		t.Fatal("Capture 仍应返回错误")
	}

	entries, err := root.ReadDir(filesystem.DirLog)
	if err != nil {
		t.Fatalf("读取日志目录失败: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "crash-") {
			t.Fatalf("无根目录时不应写崩溃文件，得到 %q", entry.Name())
		}
	}
}

func TestCrashFileIsReadableAfterWrite(t *testing.T) {
	g, root, _ := newGuard(t, crash.Options{})

	if err := g.Capture("可读性"); err == nil {
		t.Fatal("Capture 应返回错误")
	}

	files := listCrashFiles(t, root)
	if len(files) != 1 {
		t.Fatalf("应写入 1 份崩溃文件，得到 %v", files)
	}

	info, err := os.Stat(filepath.Join(root.Name(), filesystem.DirLog, files[0]))
	if err != nil {
		t.Fatalf("Stat 失败: %v", err)
	}
	if perm := info.Mode().Perm(); perm&0o400 == 0 {
		t.Fatalf("崩溃文件应可读，权限 %o", perm)
	}
}
