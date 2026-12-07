# crash-record 踩坑记录

记录崩溃文件的命名、内容与清理在不同平台上的约束。

## 崩溃文件名的跨平台约束

现象：带时间戳的文件名在 Unix 上正常，在 Windows 上创建失败。

根因：`:` 是 Windows 的保留字符，`time.RFC3339` 等常规格式直接用于文件名会失败；
`*?"<>|` 同理。文件名必须只含字母、数字与 `-`、`.`、`_`。

证据：`shared/crash/record.go` 中 `nameLayout` 为 `20060102T150405.000`，`fileName` 以
`crash-` 前缀加 `.log` 后缀拼装；测试 `TestCrashFileNameAvoidsReservedChars` 校验保留字符。

处置：时间戳去掉分隔冒号并以 UTC 输出，名称形如 `crash-20260102T030405.123.log`。
名称按字典序即时间序，清理逻辑因此可以直接排序。

遗留：毫秒精度下同一毫秒内两次崩溃会得到同名文件，后者覆盖前者。已通过测试中的间隔写入规避，
生产环境中连续两次 panic 极难出现，暂不引入序号。

## 换行与编码

现象：不同平台导出的崩溃文件在比对工具中出现差异。

根因：Go 以原样字节写文件，不做行尾转换；若内容混入外部来源的 `\r\n` 则不一致。

证据：`shared/crash/record.go` 中 `report` 统一以 `\n` 拼接；测试
`TestCrashFileContent` 断言不含 `\r\n`。

处置：正文固定 UTF-8 与 `\n`，与日志文件的 JSON 行保持一致。

遗留：无。

## 清理依赖目录读取

现象：Windows 上崩溃文件数量超过保留份数，删除未生效但没有中断记录。

根因：清理需要读取目录并按名称排序，而删除时若句柄被外部占用会失败；此时不应影响
崩溃记录本身。

证据：`shared/crash/record.go` 中 `prune` 调用 `ReadDir`，删除失败降级为 Warn 日志。

处置：`prune` 的全部失败路径只记 Warn，不向上传播；`Keep` 的默认值来自 `DefaultKeep`。

遗留：`ReadDir` 需要排序保证，已由 `filesystem.Root.ReadDir` 内部完成，调用方不要依赖
文件系统的原始顺序。
