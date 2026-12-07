package netc

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sync"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"

	"org.dpdns.clevebitr/lumen/shared/database"
)

// cookieBucket 为 Cookie 的持久化桶名。
const cookieBucket = "cookie"

// errNilStore 表示未提供存储。
var errNilStore = errors.New("netc: 存储为空")

// Cookie 为可持久化的 Cookie 记录。
type Cookie struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain"`
	Path     string    `json:"path"`
	Expires  time.Time `json:"expires"`
	Secure   bool      `json:"secure"`
	HttpOnly bool      `json:"http_only"`
	HostOnly bool      `json:"host_only"`
}

// Scope 描述一个作用域的 Cookie 概况。
type Scope struct {
	Name    string
	Count   int
	Updated time.Time
}

// CookieStore 持久化站点 Cookie。
type CookieStore interface {
	Load(scope string) ([]Cookie, error)
	Save(scope string, cookies []Cookie) error
	Delete(scope string) error
	List() ([]Scope, error)
}

// cookieFile 为单个作用域的落盘结构。
type cookieFile struct {
	Updated time.Time `json:"updated"`
	Cookies []Cookie  `json:"cookies"`
}

// DatabaseStore 以本地键值库持久化 Cookie，一个作用域一条记录。
type DatabaseStore struct {
	store *database.Store
}

// NewDatabaseStore 基于存储构造 Cookie 持久化实现。
func NewDatabaseStore(store *database.Store) (*DatabaseStore, error) {
	if store == nil {
		return nil, errNilStore
	}

	return &DatabaseStore{store: store}, nil
}

// Load 读取作用域下的有效 Cookie，无记录时返回空。
func (s *DatabaseStore) Load(scope string) ([]Cookie, error) {
	data, err := s.store.Get(cookieBucket, scope)
	if err != nil {
		return nil, nil
	}

	var record cookieFile
	if err := decodeCookies(data, &record); err != nil {
		return nil, err
	}

	return liveCookies(record.Cookies, time.Now()), nil
}

// Save 覆盖写入作用域下的 Cookie，过期项不落盘。
func (s *DatabaseStore) Save(scope string, cookies []Cookie) error {
	now := time.Now()
	data, err := encodeCookies(cookieFile{Updated: now.UTC(), Cookies: liveCookies(cookies, now)})
	if err != nil {
		return err
	}

	return s.store.Put(cookieBucket, scope, data, 0)
}

// Delete 删除作用域下的全部 Cookie。
func (s *DatabaseStore) Delete(scope string) error {
	return s.store.Delete(cookieBucket, scope)
}

// List 返回全部作用域及其 Cookie 数量。
func (s *DatabaseStore) List() ([]Scope, error) {
	keys, err := s.store.Keys(cookieBucket)
	if err != nil {
		return nil, err
	}

	out := make([]Scope, 0, len(keys))
	for _, key := range keys {
		data, err := s.store.Get(cookieBucket, key)
		if err != nil {
			continue
		}

		var record cookieFile
		if err := decodeCookies(data, &record); err != nil {
			continue
		}

		out = append(out, Scope{
			Name:    key,
			Count:   len(liveCookies(record.Cookies, time.Now())),
			Updated: record.Updated,
		})
	}

	return out, nil
}

// persistJar 包装标准库容器，变更后按作用域落库。
// agents see: .agents/memories/codes/net-client.md#Cookie 持久化的作用域与时机
type persistJar struct {
	scope string
	store CookieStore
	jar   http.CookieJar

	mu     sync.Mutex
	urls   map[string]*url.URL
	loaded bool
}

// newPersistJar 构造持久化容器并预载已存 Cookie。
func newPersistJar(scope string, store CookieStore) (*persistJar, error) {
	inner, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}

	jar := &persistJar{scope: scope, store: store, jar: inner, urls: make(map[string]*url.URL)}
	jar.mu.Lock()
	defer jar.mu.Unlock()

	jar.loadLocked()

	return jar, nil
}

// SetCookies 写入容器并落库。
func (j *persistJar) SetCookies(u *url.URL, cookies []*fhttp.Cookie) {
	j.mu.Lock()
	j.loadLocked()
	j.remember(u)
	j.jar.SetCookies(u, toStdCookies(cookies))
	snapshot := j.snapshotLocked()
	j.mu.Unlock()

	_ = j.store.Save(j.scope, snapshot)
}

// Cookies 读取容器中匹配该地址的 Cookie。
func (j *persistJar) Cookies(u *url.URL) []*fhttp.Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.loadLocked()
	j.remember(u)

	return toFhttpCookies(j.jar.Cookies(u))
}

// loadLocked 首次访问时把已存 Cookie 灌入容器，调用方须持锁。
func (j *persistJar) loadLocked() {
	if j.loaded {
		return
	}
	j.loaded = true

	stored, err := j.store.Load(j.scope)
	if err != nil {
		return
	}

	grouped := make(map[string][]*http.Cookie)
	for _, item := range liveCookies(stored, time.Now()) {
		host := item.Domain
		if host == "" {
			continue
		}
		domain := item.Domain
		if item.HostOnly {
			domain = ""
		}
		grouped[host] = append(grouped[host], &http.Cookie{
			Name:     item.Name,
			Value:    item.Value,
			Domain:   domain,
			Path:     item.Path,
			Expires:  item.Expires,
			Secure:   item.Secure,
			HttpOnly: item.HttpOnly,
		})
	}

	for host, cookies := range grouped {
		target := &url.URL{Scheme: "https", Host: host, Path: "/"}
		j.remember(target)
		j.jar.SetCookies(target, cookies)
	}
}

// remember 记录出现过的地址，供快照遍历。
func (j *persistJar) remember(u *url.URL) {
	if u == nil || u.Host == "" {
		return
	}

	key := u.Host + u.Path
	if _, ok := j.urls[key]; !ok {
		j.urls[key] = &url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}
	}
}

// snapshotLocked 汇总各地址可见的 Cookie，按域名、路径与名称去重。
func (j *persistJar) snapshotLocked() []Cookie {
	seen := make(map[string]struct{})
	out := make([]Cookie, 0, len(j.urls))

	for _, target := range j.urls {
		for _, item := range j.jar.Cookies(target) {
			domain := item.Domain
			hostOnly := domain == ""
			if hostOnly {
				domain = hostOnlyHost(target.Host)
			}
			path := item.Path
			if path == "" {
				path = "/"
			}

			key := domain + "|" + path + "|" + item.Name
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}

			out = append(out, Cookie{
				Name:     item.Name,
				Value:    item.Value,
				Domain:   domain,
				Path:     path,
				Expires:  item.Expires,
				Secure:   item.Secure,
				HttpOnly: item.HttpOnly,
				HostOnly: hostOnly,
			})
		}
	}

	return out
}

// hostOnlyHost 去掉端口，得到 host-only Cookie 的归属主机。
func hostOnlyHost(host string) string {
	if stripped, _, err := net.SplitHostPort(host); err == nil {
		return stripped
	}

	return host
}

// liveCookies 过滤掉已过期的记录。
func liveCookies(cookies []Cookie, now time.Time) []Cookie {
	out := make([]Cookie, 0, len(cookies))
	for _, item := range cookies {
		if !item.Expires.IsZero() && !now.Before(item.Expires) {
			continue
		}
		out = append(out, item)
	}

	return out
}

// encodeCookies 将记录序列化为 JSON。
func encodeCookies(record cookieFile) ([]byte, error) {
	return json.Marshal(record)
}

// decodeCookies 从 JSON 还原记录。
func decodeCookies(data []byte, out *cookieFile) error {
	return json.Unmarshal(data, out)
}

// toStdCookies 转换为标准库 Cookie。
func toStdCookies(cookies []*fhttp.Cookie) []*http.Cookie {
	out := make([]*http.Cookie, 0, len(cookies))
	for _, item := range cookies {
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

// toFhttpCookies 转换为 fhttp Cookie。
func toFhttpCookies(cookies []*http.Cookie) []*fhttp.Cookie {
	out := make([]*fhttp.Cookie, 0, len(cookies))
	for _, item := range cookies {
		out = append(out, &fhttp.Cookie{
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
