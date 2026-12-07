package spider

// Class 为站点分类。
type Class struct {
	TypeID   string `json:"type_id"`
	TypeName string `json:"type_name"`
}

// FilterValue 为筛选项的单个取值。
type FilterValue struct {
	Name  string `json:"n"`
	Value string `json:"v"`
}

// Filter 为分类下的筛选维度。
type Filter struct {
	Key    string        `json:"key"`
	Name   string        `json:"name"`
	Values []FilterValue `json:"value"`
}

// Vod 为列表与详情共用的条目，字段名对齐 CatVod。
type Vod struct {
	ID       string `json:"vod_id"`
	Name     string `json:"vod_name"`
	Pic      string `json:"vod_pic,omitempty"`
	Remarks  string `json:"vod_remarks,omitempty"`
	Year     string `json:"vod_year,omitempty"`
	Area     string `json:"vod_area,omitempty"`
	Actor    string `json:"vod_actor,omitempty"`
	Director string `json:"vod_director,omitempty"`
	Content  string `json:"vod_content,omitempty"`
	PlayFrom string `json:"vod_play_from,omitempty"`
	PlayURL  string `json:"vod_play_url,omitempty"`
}

// PlayInfo 为播放一集的出参。
type PlayInfo struct {
	Parse    int               `json:"parse"`
	JX       int               `json:"jx"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"header,omitempty"`
	Subtitle string            `json:"subtitle,omitempty"`
	// Hook 为真时由反代逐请求回调规则的 proxy 方法。
	Hook bool `json:"hook,omitempty"`
}

// ProxyResult 为反代回调的单次结果，二选一：跳转地址或直接内容。
type ProxyResult struct {
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"header,omitempty"`
	Body        string            `json:"body,omitempty"`
	ContentType string            `json:"contentType,omitempty"`
	Status      int               `json:"status,omitempty"`
}

// LiveGroup 为直播分组，仅用于结构化来源。
type LiveGroup struct {
	Name     string        `json:"name"`
	Channels []LiveChannel `json:"channel"`
}

// LiveChannel 为单个频道。
type LiveChannel struct {
	Name   string   `json:"name"`
	Number string   `json:"number,omitempty"`
	Logo   string   `json:"logo,omitempty"`
	EPG    string   `json:"epg,omitempty"`
	URLs   []string `json:"urls"`
}
