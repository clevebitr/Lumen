// Package proxy 提供只绑定回环地址的本地反代服务。
package proxy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	netc "org.dpdns.clevebitr/lumen/core/net"
	"org.dpdns.clevebitr/lumen/shared/crash"
)

// 默认参数与路径前缀。
const (
	DefaultTTL    = 30 * time.Minute
	DefaultLimit  = 256
	DefaultOrigin = "*"
	PathPrefix    = "/v/"
)

// Target 为一次受管的反代目标。
type Target struct {
	URL     string
	Headers map[string]string
}

// Options 为服务构造参数，零值字段取默认值。
type Options struct {
	TTL    time.Duration
	Limit  int
	Origin string
	Guard  *crash.Guard
}

// Server 为本地反代服务，仅监听回环地址。
type Server struct {
	client *netc.Client
	opts   Options

	mu      sync.Mutex
	entries map[string]entry
	base    string
	server  *http.Server
	listen  net.Listener
}

// entry 为已登记的目标，过期后不再服务。
type entry struct {
	target  Target
	expires time.Time
}

// New 构造反代服务，客户端不可为空。
func New(client *netc.Client, opts Options) (*Server, error) {
	if client == nil {
		return nil, errors.New("proxy: 客户端为空")
	}

	return &Server{client: client, opts: normalize(opts), entries: make(map[string]entry)}, nil
}

// Start 绑定 127.0.0.1 的随机端口，返回基址。
// agents see: .agents/memories/codes/proxy-server.md#Android 明文回环被默认拦截
func (s *Server) Start() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("proxy: 绑定回环端口失败: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc(PathPrefix, s.serve)

	s.listen = listener
	s.base = "http://" + listener.Addr().String()
	s.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	go s.run(listener)

	return s.base, nil
}

// BaseURL 返回基址，未启动时为空。
func (s *Server) BaseURL() string {
	return s.base
}

// Register 登记目标并返回可播放的相对路径。
func (s *Server) Register(target Target) (string, error) {
	if target.URL == "" {
		return "", errors.New("proxy: 目标地址为空")
	}

	id, err := newID()
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneLocked()
	s.entries[id] = entry{target: target, expires: time.Now().Add(s.opts.TTL)}
	for len(s.entries) > s.opts.Limit {
		s.evictLocked()
	}

	return PathPrefix + id, nil
}

// Close 关闭监听并等待在途请求结束。
func (s *Server) Close() error {
	if s.server == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := s.server.Shutdown(ctx); err != nil {
		return fmt.Errorf("proxy: 关闭服务失败: %w", err)
	}

	return nil
}

// run 启动服务循环，panic 由崩溃兜底记录。
func (s *Server) run(listener net.Listener) {
	serve := func() {
		_ = s.server.Serve(listener)
	}
	if s.opts.Guard == nil {
		serve()

		return
	}

	s.opts.Guard.Run(serve)
}

// serve 处理单次反代请求。
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.writeCORS(w)

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)

		return
	}

	target, ok := s.lookup(strings.TrimPrefix(r.URL.Path, PathPrefix))
	if !ok {
		http.Error(w, "target not found", http.StatusNotFound)

		return
	}

	request := netc.Request{
		Method: r.Method,
		URL:    target.URL,
		Header: requestHeaders(r.Header, target.Headers),
	}

	resp, err := s.client.Do(r.Context(), request)
	if err != nil {
		if r.Context().Err() == nil {
			http.Error(w, "upstream failed", http.StatusBadGateway)
		}

		return
	}
	defer resp.Body.Close()

	copyResponseHeaders(w.Header(), resp.Header)
	s.writeCORS(w)
	w.WriteHeader(resp.Status)
	stream(w, resp.Body)
}

// lookup 返回未过期的目标。
func (s *Server) lookup(id string) (Target, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	found, ok := s.entries[id]
	if !ok {
		return Target{}, false
	}
	if time.Now().After(found.expires) {
		delete(s.entries, id)

		return Target{}, false
	}

	return found.target, true
}

// pruneLocked 清理过期目标，调用方须持锁。
func (s *Server) pruneLocked() {
	now := time.Now()
	for id, found := range s.entries {
		if now.After(found.expires) {
			delete(s.entries, id)
		}
	}
}

// evictLocked 淘汰最早过期的目标，调用方须持锁。
func (s *Server) evictLocked() {
	var (
		oldestID  string
		oldestExp time.Time
	)

	for id, found := range s.entries {
		if oldestID == "" || found.expires.Before(oldestExp) {
			oldestID, oldestExp = id, found.expires
		}
	}
	if oldestID != "" {
		delete(s.entries, oldestID)
	}
}

// writeCORS 写入跨域响应头，预检与普通请求一致。
func (s *Server) writeCORS(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Access-Control-Allow-Origin", s.opts.Origin)
	header.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	header.Set("Access-Control-Allow-Headers", "Range, If-Range, If-None-Match, If-Modified-Since, Origin, Accept")
	header.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges, ETag, Last-Modified")
	header.Set("Access-Control-Max-Age", "600")
	if s.opts.Origin != "*" {
		header.Add("Vary", "Origin")
	}
}

// requestHeaders 合并入站请求头与目标固定头，丢弃逐跳头。
func requestHeaders(incoming http.Header, fixed map[string]string) map[string][]string {
	out := make(map[string][]string, len(incoming)+len(fixed))
	for key, values := range incoming {
		if isHopByHop(key) || strings.EqualFold(key, "Host") {
			continue
		}
		out[key] = append([]string(nil), values...)
	}

	for key, value := range fixed {
		out[key] = []string{value}
	}

	return out
}

// copyResponseHeaders 复制可回传的响应头。
func copyResponseHeaders(dst http.Header, src map[string][]string) {
	for key, values := range src {
		if isHopByHop(key) {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

// isHopByHop 判断逐跳头，不得跨代理转发。
func isHopByHop(key string) bool {
	switch strings.ToLower(key) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade":
		return true
	}

	return false
}

// stream 边读边写并逐块刷出，避免播放端等待整段缓冲。
// agents see: .agents/memories/codes/proxy-server.md#Range 与流式转发
func stream(w http.ResponseWriter, body io.Reader) {
	controller := http.NewResponseController(w)
	buf := make([]byte, 32<<10)

	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			_ = controller.Flush()
		}
		if err != nil {
			return
		}
	}
}

// newID 生成不可枚举的目标标识。
func newID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("proxy: 生成目标标识失败: %w", err)
	}

	return hex.EncodeToString(buf[:]), nil
}

// normalize 补齐未设置的选项。
func normalize(opts Options) Options {
	if opts.TTL <= 0 {
		opts.TTL = DefaultTTL
	}
	if opts.Limit <= 0 {
		opts.Limit = DefaultLimit
	}
	if opts.Origin == "" {
		opts.Origin = DefaultOrigin
	}

	return opts
}
