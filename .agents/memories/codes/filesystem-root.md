# filesystem-root 踩坑记录

记录 `shared/filesystem` 的实现约束与两处不显然的标准库行为。

## 绝对路径不承担越界防护

现象：`Root.Path` 依据路径片段拼出绝对路径，调用方若再交给 `os.*` 使用，越界防护即失效。

根因：路径约束由 `os.Root` 在系统调用层落实，而非字符串校验。绝对路径脱离了 `os.Root`，
其安全语义不复存在，故 `Path` 只可用于展示与交给外部接口。

证据：`shared/filesystem/root.go:88` 处的指针；同文件 `root.go:46` 与 `root.go:79` 分别以
`os.OpenRoot` 取得根视图与子视图。

处置：约束统一由 `Root` 的方法承担，`Path` 保留但不参与校验。此前基于
`strings.HasPrefix` 的字符串前缀校验已移除，该方案无法拦截指向根目录之外的符号链接。
`TestMethodsRejectSymlinkEscape` 覆盖此场景。

遗留：`os.Root` 自 Go 1.24 起提供，模块因此要求 Go 1.24 以上；当前 `go.mod` 声明为 1.27.4。
`Root` 与 `Sub` 各持一个句柄，调用方须逐次 `Close`。

## Windows 目录落盘

现象：Windows 目标下每次 `AtomicWrite` 均返回错误，而目标文件实际已写入。

根因：落盘目录依赖对目录句柄调用 `File.Sync`，Windows 的 `FlushFileBuffers` 不接受目录句柄。
该失败发生在重命名完成之后，故错误与文件状态不一致。

证据：`shared/filesystem/sync_unix.go` 为非 Windows 实现；`shared/filesystem/sync_windows.go:5`
处为空实现并留有指针。

处置：以 `//go:build` 分平台，Windows 跳过目录落盘，重命名的持久性由文件自身落盘保证。
证据为推断而非实测：本机仅验证了交叉编译通过，未在 Windows 上运行。

遗留：需在 Windows 主机上实测一次 `AtomicWrite`，确认返回值为 nil。此项未纳入现有测试。

## RemoveAll 越界校验的短路

现象：`Root.RemoveAll("nope/../../outside.txt")` 返回 nil，未报越界。

根因：`os.Root.RemoveAll` 逐段解析路径，遇到首个不存在的分量即按 `RemoveAll` 语义视为
「无事可做」并返回 nil，越界校验来不及触发。首段存在时则正常返回 `path escapes from parent`。

证据：以临时目录复现，`RemoveAll("a/../../outside.txt")` 返回越界错误，而
`RemoveAll("nope/../../outside.txt")` 返回 nil；两种情况根目录外的文件均未被删除。

处置：不改行为，仅以注释与 `TestRemoveAllSkipsEscapeCheckOnMissing` 固定预期。调用方不得
以 `RemoveAll` 的错误返回判断路径合法性，越界拦截只保证「不会写到根目录之外」。

遗留：若后续需要「路径非法即报错」的语义，应改用 `Lstat` 前置校验，而非依赖 `RemoveAll`。
