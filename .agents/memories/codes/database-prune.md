# database-prune 踩坑记录

记录 `shared/database` 的过期清理与容量收缩的实现约束。

## 按访问时间剔除的代价

现象：桶内记录较多时 `Enforce` 明显变慢；若每次读取都回写访问时间，写入抖动显著。

根因：bbolt 没有原生 TTL 与 LRU。过期时间与访问时间只能编码进值头；严格 LRU 要求在每次读后
写回时间，等于把读变成写，事务提交时触发 fsync。`Enforce` 需要全桶扫描并按访问时间排序，
复杂度为 O(n log n)。

证据：`shared/database/store.go` 的 `touch` 以 `accessRefresh`（5 分钟）为回写阈值；
`shared/database/prune.go` 的 `Enforce` 先扫描再排序删除，`Sweep` 只删过期项。

处置：访问时间回写节流为每键 5 分钟一次；`Sweep` 与 `Enforce` 由调用方按需触发，不做后台常驻
协程，避免与崩溃兜底的 goroutine 生命周期耦合。

遗留：5 分钟内的访问顺序会失真，极端情况下剔除的不是最久未用项。桶内记录上万时，应改为按过期
时间分桶或维护独立索引，而不是全桶扫描。
