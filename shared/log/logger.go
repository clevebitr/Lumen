// Package log 提供内核与导出层共用的分级日志。
package log

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

// 日志文件的默认位置与轮转参数。
const (
	DefaultFile    = "kernel.log"
	DefaultMaxSize = 8 << 20
	DefaultKeep    = 3
)

// Options 为日志构造参数，零值字段取默认值。
type Options struct {
	Level   slog.Level
	Mirror  bool
	Sink    Sink
	MaxSize int64
	Keep    int
}

// Sink 接收单条日志，供宿主转投自身日志通道。
type Sink func(level slog.Level, line string)

// Logger 同时写入文件、stderr 与宿主回调。
type Logger struct {
	slog *slog.Logger
	file *rotatingWriter
}

// New 按选项构造日志，文件打开失败即返回错误。
func New(root *filesystem.Root, opts Options) (*Logger, error) {
	if root == nil {
		return nil, errors.New("log: 根目录为空")
	}

	opts = normalize(opts)
	file := &rotatingWriter{
		root:    root,
		rel:     filepath.Join(filesystem.DirLog, DefaultFile),
		maxSize: opts.MaxSize,
		keep:    opts.Keep,
	}
	if err := file.open(); err != nil {
		return nil, err
	}

	handlers := []slog.Handler{
		slog.NewJSONHandler(file, &slog.HandlerOptions{Level: opts.Level, ReplaceAttr: utcTime}),
	}
	if opts.Mirror {
		handlers = append(handlers, slog.NewTextHandler(os.Stderr,
			&slog.HandlerOptions{Level: opts.Level, ReplaceAttr: utcTime}))
	}
	if opts.Sink != nil {
		handlers = append(handlers, newSinkHandler(opts.Sink, opts.Level))
	}

	return &Logger{slog: slog.New(fanout(handlers)), file: file}, nil
}

// Slog 返回底层 logger，调用方据以记录各字段。
func (l *Logger) Slog() *slog.Logger {
	return l.slog
}

// Enabled 报告该级别是否会被记录。
func (l *Logger) Enabled(level slog.Level) bool {
	return l.slog.Enabled(context.Background(), level)
}

// Debug 记录 Debug 级日志。
func (l *Logger) Debug(msg string, args ...any) {
	l.slog.Debug(msg, args...)
}

// Info 记录 Info 级日志。
func (l *Logger) Info(msg string, args ...any) {
	l.slog.Info(msg, args...)
}

// Warn 记录 Warn 级日志。
func (l *Logger) Warn(msg string, args ...any) {
	l.slog.Warn(msg, args...)
}

// Error 记录 Error 级日志。
func (l *Logger) Error(msg string, args ...any) {
	l.slog.Error(msg, args...)
}

// Log 按给定级别记录。
func (l *Logger) Log(level slog.Level, msg string, args ...any) {
	l.slog.Log(context.Background(), level, msg, args...)
}

// With 返回附加固定属性的子 logger，共用写入目标。
func (l *Logger) With(args ...any) *Logger {
	return &Logger{slog: l.slog.With(args...), file: l.file}
}

// WithGroup 返回按组归集属性的子 logger，共用写入目标。
func (l *Logger) WithGroup(name string) *Logger {
	return &Logger{slog: l.slog.WithGroup(name), file: l.file}
}

// Close 关闭日志文件并停止后续写入。
func (l *Logger) Close() error {
	return l.file.Close()
}

// normalize 补齐未设置的选项。
func normalize(opts Options) Options {
	if opts.MaxSize <= 0 {
		opts.MaxSize = DefaultMaxSize
	}
	if opts.Keep <= 0 {
		opts.Keep = DefaultKeep
	}

	return opts
}

// utcTime 统一时间字段为 UTC，避免设备时区不同导致日志顺序错乱。
func utcTime(groups []string, a slog.Attr) slog.Attr {
	if a.Key != slog.TimeKey || len(groups) != 0 {
		return a
	}
	if t, ok := a.Value.Any().(time.Time); ok {
		return slog.Time(slog.TimeKey, t.UTC())
	}

	return a
}

// fanout 将单条记录分发给全部目标。
type fanout []slog.Handler

func (f fanout) Enabled(ctx context.Context, level slog.Level) bool {
	for _, h := range f {
		if h.Enabled(ctx, level) {
			return true
		}
	}

	return false
}

func (f fanout) Handle(ctx context.Context, r slog.Record) error {
	var first error
	for _, h := range f {
		if !h.Enabled(ctx, r.Level) {
			continue
		}
		if err := h.Handle(ctx, r); err != nil && first == nil {
			first = err
		}
	}

	return first
}

func (f fanout) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := make(fanout, len(f))
	for i, h := range f {
		next[i] = h.WithAttrs(attrs)
	}

	return next
}

func (f fanout) WithGroup(name string) slog.Handler {
	next := make(fanout, len(f))
	for i, h := range f {
		next[i] = h.WithGroup(name)
	}

	return next
}

// sinkHandler 将文本行交予宿主回调。
// agents see: .agents/memories/codes/log-logger.md#宿主回调跨 cgo 的约束
type sinkHandler struct {
	sink Sink
	mu   *sync.Mutex
	buf  *bytes.Buffer
	h    slog.Handler
}

// newSinkHandler 以文本格式渲染记录后交给回调。
func newSinkHandler(sink Sink, level slog.Level) *sinkHandler {
	buf := new(bytes.Buffer)

	return &sinkHandler{
		sink: sink,
		mu:   new(sync.Mutex),
		buf:  buf,
		h:    slog.NewTextHandler(buf, &slog.HandlerOptions{Level: level, ReplaceAttr: utcTime}),
	}
}

func (s *sinkHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return s.h.Enabled(ctx, level)
}

func (s *sinkHandler) Handle(ctx context.Context, r slog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.buf.Reset()
	if err := s.h.Handle(ctx, r); err != nil {
		return err
	}

	s.sink(r.Level, strings.TrimRight(s.buf.String(), "\n"))

	return nil
}

func (s *sinkHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &sinkHandler{sink: s.sink, mu: s.mu, buf: s.buf, h: s.h.WithAttrs(attrs)}
}

func (s *sinkHandler) WithGroup(name string) slog.Handler {
	return &sinkHandler{sink: s.sink, mu: s.mu, buf: s.buf, h: s.h.WithGroup(name)}
}
