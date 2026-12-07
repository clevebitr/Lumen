package netc

import (
	"context"
	"io"
)

// Session 为站点作用域的请求上下文，承载固定请求头。
type Session struct {
	client  *Client
	headers map[string][]string
}

// NewSession 基于客户端建立会话，headers 可为空。
func (c *Client) NewSession(headers map[string]string) *Session {
	session := &Session{client: c, headers: make(map[string][]string, len(headers))}
	for key, value := range headers {
		session.headers[key] = []string{value}
	}

	return session
}

// Set 设置会话级请求头。
func (s *Session) Set(key, value string) {
	s.headers[key] = []string{value}
}

// Request 按会话头构造并发送请求。
func (s *Session) Request(ctx context.Context, method, target string, body io.Reader) (*Response, error) {
	header := make(map[string][]string, len(s.headers))
	for key, values := range s.headers {
		header[key] = append([]string(nil), values...)
	}

	return s.client.Do(ctx, Request{Method: method, URL: target, Header: header, Body: body})
}

// Client 返回会话所属客户端。
func (s *Session) Client() *Client {
	return s.client
}
