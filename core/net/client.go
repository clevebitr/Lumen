// Package netc 提供带浏览器指纹的出站 HTTP 客户端。
package netc

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

// 默认参数。
const (
	DefaultProfile = "chrome_150"
	DefaultTimeout = 15 * time.Second
)

// Options 为客户端构造参数，零值字段取默认值。
type Options struct {
	Profile    string
	Timeout    time.Duration
	Proxy      string
	Follow     bool
	ForceHTTP1 bool
	Scope      string
	Store      CookieStore
}

// Request 描述一次出站请求。
type Request struct {
	Method string
	URL    string
	Header map[string][]string
	Body   io.Reader
}

// Response 为出站响应，Body 由调用方关闭。
// agents see: .agents/memories/codes/net-client.md#fhttp 与标准库的类型隔离
type Response struct {
	Status int
	Header map[string][]string
	Body   io.ReadCloser
}

// Client 为单站点作用域的指纹客户端，持有独立 Cookie 与连接池。
// agents see: .agents/memories/codes/net-client.md#H2 指纹与体积的取舍
type Client struct {
	http    tls_client.HttpClient
	profile string
}

// NewClient 构造指纹客户端，未设置的选项取默认值。
func NewClient(opts Options) (*Client, error) {
	opts = normalize(opts)

	profile, ok := profiles.MappedTLSClients[opts.Profile]
	if !ok {
		return nil, fmt.Errorf("netc: 未知的浏览器指纹 %q", opts.Profile)
	}

	// Cookie 容器须显式传入，缺省时 Set-Cookie 会被静默丢弃。
	// agents see: .agents/memories/codes/net-client.md#Cookie 容器需显式启用
	var jar fhttp.CookieJar = tls_client.NewCookieJar()
	if opts.Store != nil && opts.Scope != "" {
		persisted, err := newPersistJar(opts.Scope, opts.Store)
		if err != nil {
			return nil, fmt.Errorf("netc: 建立 Cookie 容器失败: %w", err)
		}
		jar = persisted
	}

	options := []tls_client.HttpClientOption{
		tls_client.WithClientProfile(profile),
		tls_client.WithCookieJar(jar),
		tls_client.WithDialer(net.Dialer{Timeout: opts.Timeout, KeepAlive: 30 * time.Second}),
	}
	if !opts.Follow {
		options = append(options, tls_client.WithNotFollowRedirects())
	}
	if opts.Proxy != "" {
		options = append(options, tls_client.WithProxyUrl(opts.Proxy))
	}
	if opts.ForceHTTP1 {
		options = append(options, tls_client.WithForceHttp1())
	}

	client, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), options...)
	if err != nil {
		return nil, fmt.Errorf("netc: 建立客户端失败: %w", err)
	}

	return &Client{http: client, profile: opts.Profile}, nil
}

// Profile 返回所用的浏览器指纹名。
func (c *Client) Profile() string {
	return c.profile
}

// Do 发出请求，超时与取消由 ctx 负责。
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	built, err := fhttp.NewRequestWithContext(ctx, req.Method, req.URL, req.Body)
	if err != nil {
		return nil, fmt.Errorf("netc: 构造请求失败: %w", err)
	}
	for key, values := range req.Header {
		for _, value := range values {
			built.Header.Add(key, value)
		}
	}

	resp, err := c.http.Do(built)
	if err != nil {
		return nil, fmt.Errorf("netc: 请求失败: %w", err)
	}

	return &Response{Status: resp.StatusCode, Header: map[string][]string(resp.Header), Body: resp.Body}, nil
}

// Cookies 返回指定地址下的 Cookie 副本。
func (c *Client) Cookies(target *url.URL) []*http.Cookie {
	stored := c.http.GetCookies(target)
	out := make([]*http.Cookie, 0, len(stored))
	for _, item := range stored {
		out = append(out, &http.Cookie{
			Name:     item.Name,
			Value:    item.Value,
			Path:     item.Path,
			Domain:   item.Domain,
			Expires:  item.Expires,
			Secure:   item.Secure,
			HttpOnly: item.HttpOnly,
		})
	}

	return out
}

// SetCookies 写入指定地址的 Cookie。
func (c *Client) SetCookies(target *url.URL, cookies []*http.Cookie) {
	stored := make([]*fhttp.Cookie, 0, len(cookies))
	for _, item := range cookies {
		stored = append(stored, &fhttp.Cookie{
			Name:     item.Name,
			Value:    item.Value,
			Path:     item.Path,
			Domain:   item.Domain,
			Expires:  item.Expires,
			Secure:   item.Secure,
			HttpOnly: item.HttpOnly,
		})
	}

	c.http.SetCookies(target, stored)
}

// Close 释放连接与后台资源。
func (c *Client) Close() {
	c.http.Close()
}

// normalize 补齐未设置的选项。
func normalize(opts Options) Options {
	if opts.Profile == "" {
		opts.Profile = DefaultProfile
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}

	return opts
}
