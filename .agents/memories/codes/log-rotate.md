# log-rotate 踩坑记录

记录日志单文件轮转的实现约束，重点为平台差异。

## Windows 轮转须先关闭句柄

现象：Windows 上轮转失败，日志停在旧文件继续增长，或轮转后归档缺失。

根因：Windows 对已打开的文件加共享锁，`Rename`、`Remove` 一个仍有句柄的文件会返回共享冲突。
Unix 无此限制，同一份代码在 Linux 与 Android 上正常，只在 Windows 上暴露。

证据：`shared/log/rotate.go` 中 `rotate` 首步即调用 `close`，随后才做 `RemoveAll` 与 `Rename`。
`shared/filesystem/root.go` 的 `RemoveAll` 与 `Rename` 直接转调 `os.Root`，未额外处理共享冲突。

处置：轮转顺序固定为「关闭当前文件、删除最旧归档、逐个后移、当前文件改为 .1、重开新文件」。
该顺序在 Unix 上同样成立，故不按平台分支，避免两份实现漂移。

遗留：未在 Windows 主机上实测。若宿主另开句柄读取日志文件（例如导出日志），轮转仍会失败，
此时按下一节降级处理。

## 轮转失败降级而非中断

现象：磁盘满或文件被占用时，若不处理，后续每条记录都失败，日志完全中断。

根因：写路径上抛出的错误由 `slog` 丢弃，无法回传给调用方，若同时停止写入则彻底静默。

证据：`shared/log/rotate.go` 中 `Write` 在 `rotate` 失败后记一条 stderr 提示，重新打开既有文件
继续追加；`report` 为该提示的唯一出口。

处置：轮转失败视作可降级事件，优先保证记录不丢。文件体积上限在此情形下不再生效。

遗留：Android 上 stderr 不可见，降级提示实际丢失；后续可改为把该提示写入日志文件自身，
代价是轮转失败时写日志文件同样可能失败。

## 追加写入的跨进程语义

现象：多进程同时写同一日志文件时，Windows 上可能出现记录交错或截断。

根因：Go 在 Windows 上以「定位到末尾再写」模拟 `O_APPEND`，与 Unix 的内核级原子追加不同。
单进程多协程由 `rotatingWriter.mu` 串行化，不受影响。

证据：`shared/log/rotate.go` 中 `open` 使用 `O_CREATE|O_APPEND|O_WRONLY`，写入由 `mu` 保护。

处置：按单写者设计，不实现跨进程锁。`flock` 与 `LockFileEx` 语义与可用性不一，不作为本期范围。

遗留：若日后 `cmd/tvmux` 与内核同时写同一目录，须改为各写各的文件，或在 `bind` 层保证单写者。
