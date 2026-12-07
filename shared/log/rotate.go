package log

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"sync"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

// rotatingWriter 以单文件轮转方式写入日志。
// agents see: .agents/memories/codes/log-rotate.md#Windows 轮转须先关闭句柄
type rotatingWriter struct {
	root    *filesystem.Root
	rel     string
	maxSize int64
	keep    int

	mu   sync.Mutex
	file *os.File
	size int64
}

// Write 在超过阈值时先轮转再写入。
func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.maxSize > 0 && w.size+int64(len(p)) > w.maxSize {
		if err := w.rotate(); err != nil {
			w.report(err)
			if w.file == nil {
				if openErr := w.open(); openErr != nil {
					return 0, openErr
				}
			}
		}
	}

	n, err := w.file.Write(p)
	w.size += int64(n)

	return n, err
}

// Close 关闭当前文件。
func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.close()
}

// open 打开当前文件并从磁盘恢复已有长度。
func (w *rotatingWriter) open() error {
	f, err := w.root.OpenFile(w.rel, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}

	info, err := f.Stat()
	if err != nil {
		f.Close()

		return fmt.Errorf("log: 查询日志文件失败: %w", err)
	}

	w.file = f
	w.size = info.Size()

	return nil
}

// close 关闭文件并清空句柄。
func (w *rotatingWriter) close() error {
	if w.file == nil {
		return nil
	}

	err := w.file.Close()
	w.file = nil

	return err
}

// rotate 依次后移归档文件，再以新文件顶替当前文件。
func (w *rotatingWriter) rotate() error {
	if err := w.close(); err != nil {
		w.report(err)
	}

	for i := w.keep; i >= 2; i-- {
		dst := w.rel + "." + strconv.Itoa(i)
		src := w.rel + "." + strconv.Itoa(i-1)
		w.root.RemoveAll(dst)
		if err := w.root.Rename(src, dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}

	w.root.RemoveAll(w.rel + ".1")
	if err := w.root.Rename(w.rel, w.rel+".1"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return w.open()
}

// report 将内部错误写入 stderr，避免轮转失败被静默吞掉。
func (w *rotatingWriter) report(err error) {
	fmt.Fprintf(os.Stderr, "log: 轮转失败: %v\n", err)
}
