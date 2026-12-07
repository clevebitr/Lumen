package spider_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"org.dpdns.clevebitr/lumen/core/spider"
)

func TestMethodTable(t *testing.T) {
	known := []string{
		spider.MethodInit, spider.MethodHome, spider.MethodHomeVideo,
		spider.MethodCategory, spider.MethodDetail, spider.MethodSearch,
		spider.MethodPlay, spider.MethodProxy, spider.MethodLive, spider.MethodDestroy,
	}
	for _, method := range known {
		if !spider.IsKnown(method) {
			t.Errorf("%q 应为已知方法", method)
		}
	}
	if spider.IsKnown("liveContent") {
		t.Fatal("未登记的方法不应被识别")
	}
}

func TestDispatchableExcludesLifecycle(t *testing.T) {
	if spider.IsDispatchable(spider.MethodInit) {
		t.Fatal("init 由内核内部处理，不应可调度")
	}
	if spider.IsDispatchable(spider.MethodDestroy) {
		t.Fatal("destroy 由内核内部处理，不应可调度")
	}
	for _, method := range []string{spider.MethodHome, spider.MethodLive, spider.MethodProxy} {
		if !spider.IsDispatchable(method) {
			t.Errorf("%q 应可调度", method)
		}
	}
}

func TestVodFieldNames(t *testing.T) {
	raw, err := json.Marshal(spider.Vod{ID: "1", Name: "剧名", PlayFrom: "线路", PlayURL: "第1集$1"})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}

	text := string(raw)
	for _, want := range []string{`"vod_id":"1"`, `"vod_name":"剧名"`, `"vod_play_from":"线路"`, `"vod_play_url":"第1集$1"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("缺少字段 %s: %s", want, text)
		}
	}
	if strings.Contains(text, `"vod_pic"`) {
		t.Fatalf("空字段应省略: %s", text)
	}
}

func TestCategoryOutputFieldNames(t *testing.T) {
	raw, err := json.Marshal(spider.CategoryOutput{Page: 1, PageCount: 2, Limit: 20, Total: 40})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}

	text := string(raw)
	for _, want := range []string{`"page":1`, `"pagecount":2`, `"limit":20`, `"total":40`, `"list":null`} {
		if !strings.Contains(text, want) {
			t.Fatalf("缺少字段 %s: %s", want, text)
		}
	}
}

func TestPlayInfoFieldNames(t *testing.T) {
	raw, err := json.Marshal(spider.PlayInfo{Parse: 0, JX: 1, URL: "http://x", Headers: map[string]string{"Referer": "r"}, Hook: true})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}

	text := string(raw)
	for _, want := range []string{`"parse":0`, `"jx":1`, `"url":"http://x"`, `"Referer":"r"`, `"hook":true`} {
		if !strings.Contains(text, want) {
			t.Fatalf("缺少字段 %s: %s", want, text)
		}
	}
}

func TestHomeOutputFilters(t *testing.T) {
	output := spider.HomeOutput{
		Class:   []spider.Class{{TypeID: "movie", TypeName: "电影"}},
		Filters: map[string][]spider.Filter{"movie": {{Key: "0", Name: "地区", Values: []spider.FilterValue{{Name: "全部", Value: ""}}}}},
	}

	raw, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}

	text := string(raw)
	for _, want := range []string{`"type_id":"movie"`, `"type_name":"电影"`, `"n":"全部"`, `"v":""`} {
		if !strings.Contains(text, want) {
			t.Fatalf("缺少字段 %s: %s", want, text)
		}
	}
}

func TestLiveOutputIsText(t *testing.T) {
	raw, err := json.Marshal(spider.LiveOutput{Content: "#EXTM3U\n"})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if !strings.Contains(string(raw), `"content":"#EXTM3U\n"`) {
		t.Fatalf("直播正文应原样透传: %s", raw)
	}
}

func TestNetworkOmitsUnset(t *testing.T) {
	raw, err := json.Marshal(spider.Network{Profile: "chrome_150"})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}

	text := string(raw)
	if strings.Contains(text, "forceHTTP1") || strings.Contains(text, "followRedirect") {
		t.Fatalf("未设置的指针字段应省略: %s", text)
	}
}

func TestErrorWrap(t *testing.T) {
	base := spider.NewError(spider.CodeSite, "站点缺失")
	wrapped := spider.Wrap(spider.CodeRuntime, base)
	if !errors.Is(wrapped, base) {
		t.Fatal("已类型化的错误应原样返回")
	}
	if spider.CodeOf(wrapped) != spider.CodeSite {
		t.Fatalf("错误码 = %q", spider.CodeOf(wrapped))
	}

	plain := spider.Wrap(spider.CodeRule, errors.New("脚本抛错"))
	if spider.CodeOf(plain) != spider.CodeRule {
		t.Fatalf("普通错误应按给定码包装，得到 %q", spider.CodeOf(plain))
	}
	var typed *spider.Error
	if !errors.As(plain, &typed) || !typed.Retryable {
		t.Fatal("包装后的错误默认可重试")
	}
	if spider.CodeOf(errors.New("裸错误")) != "" {
		t.Fatal("非契约错误应返回空码")
	}
}
