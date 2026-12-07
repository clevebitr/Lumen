# filemanager-manager 踩坑记录

记录 `core/filemanager` 的命名、配额与分层约束。

## 命名空间的命名与映射

现象：以站点键直接拼路径时，含 `:`、`/`、`*`、`?` 的键在 Windows 上创建失败，含 `/` 的键
还会跳出命名空间。

根因：文件名可用字符集远小于业务键的字符集。`:` 是 Windows 保留字符；`/` 与 `\` 是分隔符；
以 `..` 开头的键可直接越出目录。

证据：`core/filemanager/manager.go` 的 `path` 先以 `validSpace` 校验命名空间（仅字母、数字、
连字符、下划线），再以 `encodeName` 做 Base64URL 编码生成文件名；`decodeName` 在 `List`
时还原。测试 `TestKeyWithReservedChars` 覆盖含保留字符与中文的键。

处置：命名空间保持可读（目录名直接可见，便于排障与整体删除），键一律编码为定长可逆字符串。
命名空间不编码而是校验，因为命名空间来自代码常量而非外部输入，可读性收益更大。

遗留：编码后文件名长度约为键的 4/3，键上限取 512 字节，避免超过常见文件系统的单名限制。

## 配额淘汰按修改时间

现象：缓存目录无限增长，直到磁盘写满或系统清理。

根因：原子写只保证单文件完整性，不管理总体积。条目数与字节数都需要显式上限。

证据：`core/filemanager/manager.go` 的 `Save` 在写入后调用 `enforceLocked`，按条目数与字节
总量双阈值淘汰；`listLocked` 按修改时间升序排序，先删最旧。测试 `TestEnforceByEntries` 与
`TestEnforceByBytes` 覆盖两种阈值。

处置：淘汰以文件修改时间为序，而非访问时间。原因是访问时间需要每次读取都更新时间戳，
与 `database` 的访问时间回写同理会造成读放大，而文件缓存的重建成本低于此代价。

遗留：`List` 与 `Size` 需要遍历目录并逐条 `Stat`，条目数上千时开销明显；若日后规则缓存量大，
应改为按哈希分桶目录，避免单目录膨胀。

## shared 不可依赖 core

现象：希望 `shared/database` 或 `shared/log` 复用 `filemanager` 的高级能力。

根因：`filemanager` 位于 `core` 层，依赖 `shared/filesystem`。若 `shared` 反向依赖 `core`，
就形成循环，且底座层将绑定上层策略（配额、命名空间）。

证据：`core/filemanager/manager.go` 仅导入 `shared/filesystem`；`shared` 下各包未导入任何
`core` 包。

处置：分层职责固定为——`filesystem` 提供路径约束与原子写原语，`filemanager` 在其上提供
命名空间、命名映射、配额与并发。需要冻结化的能力应下沉到 `filesystem`，而不是让 `shared`
去引用 `filemanager`。

遗留：当前两层的边界靠约定维持，未加静态检查；若日后误引用，`go list` 的依赖图可发现。
