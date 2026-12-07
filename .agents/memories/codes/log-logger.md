# log-logger 踩坑记录

记录 `shared/log` 中记录分发、宿主回调与时间字段的约束。

## 宿主回调跨 cgo 的约束

现象：内核经 `bind` 把日志交给宿主时，回调跨越 cgo 边界，容易被当作普通函数调用处理。

根因：回调在每次记录时同步执行，且与文件写入共用一次 `Handle`，若回调内再调用本包记录日志，
或回调持有 Go 侧字符串引用并交给 C，会分别导致自锁与悬垂指针。

证据：`shared/log/logger.go` 中 `sinkHandler.Handle` 在持有 `sinkHandler.mu` 时调用回调；
`fanout.Handle` 按处理器顺序同步分发。

处置：回调接收的 `line` 为一次性副本，实现方不得留存；回调内禁止回调本 Logger；
`bind` 层须在把 `line` 交给 C 之前自行拷贝到 C 内存。以上约束由调用方保证，本包不做检测。

遗留：回调耗时直接计入记录耗时。若宿主侧写 logcat 成为瓶颈，需改为有界队列加独立协程，
届时须定义队列满时的丢弃策略。

## 时间字段统一 UTC

现象：不同设备时区下，日志文件按时间排序出现错位。

根因：`slog` 默认以记录发生时的本地时间格式化 `time` 字段，设备时区不同即产生不同偏移。

证据：`shared/log/logger.go` 中 `utcTime` 作为 `ReplaceAttr` 传入文件、stderr、回调三个处理器。

处置：三个处理器统一把 `time` 字段转为 UTC，文件内时间可直接比较。宿主展示时自行转本地时区。

遗留：无。

## fanout 需自行判断级别

现象：多目标分发时，低于某目标级别的记录仍被写入该目标。

根因：`slog` 的处理器约定由调用方检查 `Enabled`，`Handle` 不再复核级别。`fanout.Enabled`
只要任一目标可达即返回 true，若 `Handle` 不再逐目标判断，低级别记录会进入全部目标。

证据：`shared/log/logger.go` 中 `fanout.Handle` 先调用各处理器的 `Enabled` 再分发。

处置：`fanout.Handle` 逐目标复核级别。当前构造时三个目标级别一致，此判断用于防止日后
按目标设置不同级别时出现回归。

遗留：新增目标类型时须保持 `Enabled` 与 `Handle` 的语义成对。

## 子 logger 共享写入目标

现象：对 `With` 派生的子 logger 调用 `Close`，父 logger 的后续记录会重新打开文件，而不是静默丢弃。

根因：子 logger 复制的是同一个 `*rotatingWriter` 指针，`Close` 作用于共享目标；
`rotatingWriter.Write` 在句柄为 nil 时重新打开，故关闭不是终止状态。

证据：`shared/log/logger.go` 中 `With` 与 `WithGroup` 构造新 `Logger` 时直接复制 `file` 字段；
`shared/log/rotate.go` 中 `close` 仅置空句柄，`Write` 遇空句柄先 `open`。

处置：`Close` 视作关闭整份日志，由持有者在退出路径调用一次，子 logger 不承担生命周期。
该约定不写入代码注释，改由此处记录。

遗留：若日后需要独立生命周期的子 logger，须为 `rotatingWriter` 引入引用计数，否则无法区分最后一个使用者。
