package crash

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

// 崩溃文件名的时间格式，不含 Windows 保留字符。
const nameLayout = "20060102T150405.000"

// now 抽为变量，便于测试固定时间。
var now = time.Now

// persist 写入独立崩溃文件并清理超出保留份数的旧文件。
func (g *Guard) persist(failure *Error, at time.Time) {
	if g.root == nil {
		return
	}

	name := filepath.Join(filesystem.DirLog, fileName(at))
	if err := g.root.AtomicWrite(name, report(failure, at)); err != nil {
		g.logger.Error("崩溃文件写入失败", "err", err)

		return
	}

	g.prune()
}

// fileName 生成崩溃文件名，跨平台约束见指针。
// agents see: .agents/memories/codes/crash-record.md#崩溃文件名的跨平台约束
func fileName(at time.Time) string {
	return "crash-" + at.UTC().Format(nameLayout) + ".log"
}

// report 组装崩溃文件正文。
func report(failure *Error, at time.Time) []byte {
	var b strings.Builder

	b.WriteString("time: ")
	b.WriteString(at.UTC().Format(time.RFC3339Nano))
	b.WriteString("\npanic: ")
	b.WriteString(failure.Error())
	b.WriteString("\nstack:\n")
	b.Write(failure.Stack)

	return []byte(b.String())
}

// prune 删除超出保留份数的崩溃文件，保留较新的记录。
func (g *Guard) prune() {
	entries, err := g.root.ReadDir(filesystem.DirLog)
	if err != nil {
		g.logger.Warn("崩溃文件清理失败", "err", err)

		return
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if isCrashFile(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)

	for len(names) > g.keep {
		target := filepath.Join(filesystem.DirLog, names[0])
		names = names[1:]

		if err := g.root.RemoveAll(target); err != nil {
			g.logger.Warn("崩溃文件删除失败", "err", err)
		}
	}
}

// isCrashFile 判断是否为崩溃文件。
func isCrashFile(name string) bool {
	return strings.HasPrefix(name, "crash-") && strings.HasSuffix(name, ".log")
}
