package crash

import (
	"errors"
	"fmt"
	"runtime/debug"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
	"org.dpdns.clevebitr/lumen/shared/log"
)

// DefaultKeep 为崩溃文件的保留份数。
const DefaultKeep = 10

// Options 为崩溃兜底构造参数，零值字段取默认值。
type Options struct {
	Keep int
}

// Error 承载 panic 值与捕获时的调用栈。
type Error struct {
	Value any
	Stack []byte
}

// Error 返回 panic 值的文本形式。
func (e *Error) Error() string {
	return fmt.Sprintf("panic: %v", e.Value)
}

// Unwrap 返回被 panic 的 error，供 errors.Is 判定。
func (e *Error) Unwrap() error {
	err, _ := e.Value.(error)

	return err
}

// Guard 捕获同 goroutine 的 panic 并转为错误。
// agents see: .agents/memories/codes/crash-guard.md#仅能捕获同 goroutine 的 panic
type Guard struct {
	logger *log.Logger
	root   *filesystem.Root
	keep   int
}

// New 构造崩溃兜底，记录器不可为空，根目录可为空。
func New(logger *log.Logger, root *filesystem.Root, opts Options) (*Guard, error) {
	if logger == nil {
		return nil, errors.New("crash: 记录器为空")
	}
	if opts.Keep <= 0 {
		opts.Keep = DefaultKeep
	}

	return &Guard{logger: logger, root: root, keep: opts.Keep}, nil
}

// Capture 记录 panic 并返回可传播的错误。
func (g *Guard) Capture(value any) error {
	failure := &Error{Value: value, Stack: debug.Stack()}

	g.logger.Error("内核 panic", "panic", failure.Error(), "stack", string(failure.Stack))
	g.persist(failure, now())

	return failure
}

// Recover 供 defer 调用，捕获到 panic 时写入 err。
func (g *Guard) Recover(err *error) {
	value := recover()
	if value == nil {
		return
	}
	if captured := g.Capture(value); err != nil {
		*err = captured
	}
}

// Run 执行 fn，panic 时记录后返回。
func (g *Guard) Run(fn func()) {
	dropped := new(error)

	defer g.Recover(dropped)
	fn()
}

// Call 执行 fn，panic 时记录并作为错误返回。
func (g *Guard) Call(fn func() (string, error)) (out string, err error) {
	defer g.Recover(&err)

	return fn()
}
