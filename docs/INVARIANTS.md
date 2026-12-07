# PostGo 不变量与回归证据

本页覆盖 issue.md 和当前源码中已识别的状态、隔离和格式转换约束。本地 Git 初始化前没有可追溯提交，历史修复的证据来自工作树内的评审与测试。

## 状态转换

用 C 表示 Bolt 中已提交的工作区配置，M 表示已发布的内存配置。用 O 表示会话中有序的标签页 ID 序列，T 表示已持久化的标签页映射。H 和 S 分别表示按单调序号排序的历史正文和摘要，L 表示保留条数。

| 不变量 | 推导 |
| --- | --- |
| 每个可观察的提交边界满足 C = M | 初始化从同一个数据库事务读取清单和实体。普通写入、集合编辑和备份恢复在写锁下提交候选，再发布候选。验证失败或事务失败时，函数在发布前返回。结论按提交次数归纳。 |
| 单集合编辑只影响选中的实体 | EditCollections 按 ID 选取首个索引，同一索引最多入选一次。回调接收选中集合的深拷贝。提交前检查结果数量及对应 ID。提交只写这些键，因此其余行保留原始密文。旧数据的重复 ID 以各自在原序列中的出现序号区分。 |
| 复制文件夹不会修改原请求或行 ID | 先深拷贝子树，再重新分配副本中节点、请求和表项 ID。旧行为的反例是复制带 Header 数据的文件夹后，原请求的 Header ID 随副本一起改变。 |
| T 的键集合等于 O 中所有 ID，且 O 内 ID 唯一 | 会话增量拒绝空 ID 和重复 ID。对 O 中每个 ID，要求增量包含一个匹配的标签页，或旧索引中有该记录。仅删除旧索引中未出现在 O 的 ID，并拒绝增量中的额外 ID。标签页与索引在同一个事务中提交。 |
| H 和 S 同序号，且历史长度不超过 L | 插入以同一序号写正文和摘要。裁剪删除最早的超额数据。按 ID 删除选取该 ID 的最大序号，再删除相应记录和摘要。清空等价于裁掉全部记录。事务成功才更新内存索引。空历史满足归纳基，迁移和恢复按同序号规则重建。 |
| 历史搜索索引返回完整且按时间降序的子串匹配 | 若摘要包含查询，则包含查询的每个连续三字节片段，故该摘要一定在最短的候选列表中。索引额外检查未入索引的长摘要，长度小于三字节的查询直接检查摘要。最后对候选做完整匹配，并按降序序号输出。 |
| 认证失败的备份无法替换当前数据 | 解密和格式验证发生在替换事务之前。替换事务同时更新配置、会话、Cookie、历史正文和摘要。替换过程中的写入错误由 Bolt 回滚。归档保密性依赖用户密码、scrypt 和 AES-GCM。 |
| 响应复制和请求作用域读取不会把切片交给外部写入 | 作用域复制变量行与 TLS 配置。响应复制逐项复制 Header 值，再复制 Cookie、重定向和提示切片。表项字段为字符串、数值或布尔。修改返回值不改变原数据。 |

这些推导依赖 Go 锁和 bbolt 的事务语义。外部进程改写数据库、存储介质损坏和操作系统崩溃恢复属于底层假设。运行 `python3 scripts/check-invariants.py` 可穷举两个实体、两个标签页 ID、两个取值和最多两条历史记录的可达状态。生产代码另有迁移、重开、失败回滚和历史索引属性测试。

## 请求与格式转换

| 约束 | 推导或反例 |
| --- | --- |
| 重定向仅可在同源时沿用显式认证。Cookie Jar 额外允许同主机 HTTP→HTTPS | 对源和目标的 scheme、主机及端口分类。同源通过原策略，升级只通过 Jar 策略。其余重定向无法通过 Jar 检查，并剥离已识别的认证头、用户信息、Referer 和显式 Query API Key。TLS 配置按原始 HTTPS 源选择，重定向到其他源使用默认传输。 |
| 挑战认证与请求签名只用于原始源，NTLM 认证消息沿用挑战所在连接 | Digest、NTLM 和 AWS SigV4 装饰器只处理与原始 URL 同源的请求，且只在发送副本上写认证头。NTLM 使用独立的 HTTP/1.1 连接池，单目标最多一个连接，发送认证消息期间禁用新拨号。测试关闭挑战连接，确认认证消息不会经另一条连接发送。 |
| 普通变量按文件、环境、集合和全局降序选择 | Lookup 按固定次序返回首个命中值，空字符串也是一次命中。同一个表只纳入启用且键非空的行，重复键由最后启用的一行覆盖。 |
| 递归变量解析后仍有占位符时，调用方收到提示 | 最多执行六轮，最后遍历输出中的占位符并报告尚未报告的名称。旧行为中，将变量 a 设为自身引用会在六轮后保留该引用且不报告。 |
| 同一请求的动态变量各处使用同一值 | 两处独立的动态 UUID 就构成反例。需要多处复用时可以使用已保存的普通变量。 |
| 附件授权绑定到确认时的文件内容 | 反例是确认之后原文件被编辑。当前约束覆盖有序的绝对路径清单，发送前再次核对清单。 |
| .http 导出的请求别名全局唯一 | 对请求遍历顺序归纳。每步从基础名称及递增后缀序列中选取首个未占用名，再将其加入已使用集合。候选无限而已占用集合有限，所以每步都能找到新名称。比较时忽略 ASCII 字母大小写。 |
| multipart 边界与正文匹配 | 引擎使用实际编码生成的 Content-Type。导出 .http 时从候选中选取所有启用表项的值都不包含的边界，并将同一值用于头部和各分隔线。旧行为会把恰好含固定边界行的普通字段截断。 |
| cURL 往返保留带分号的头值和单引号正文中的续行字符 | 值与字段名先以首个冒号区分。仅在无冒号时识别以分号结尾的空请求头。词法器识别未加引号的续行，单引号内按字节保留。模糊测试发现的旧行为会丢弃值为 0; 的请求头。 |
| .http 磁盘修订能防止任意时序的外部并发覆盖 | 在读取并比较修订之后、文件替换之前，另一个进程仍可提交新内容。当前修订检查保护保存前已发生的外部编辑，应用自身的写入由同一把锁串行化。 |
| GraphQL 和响应字段提取保留大整数的原始精度 | 两个入口均保留原始 JSON token，数值不经过浮点转换。Query 则先独立转义字段值，再按键分组和原始字段顺序写回，值中的 & 无法展开成新字段。 |
| OpenAPI JSON 保留合法控制字符和原始数字 token | 合法 JSON 由原始 token 读取器解析，数字保存为独立 JSON 值。YAML 使用其相应解析器。旧行为把合法 JSON 示例中的 U+007F 交给 YAML 拒绝，复现样本保存在模糊测试语料库。 |
| 过滤侧栏不改变运行计划 | 运行器根据活跃集合和文件夹 ID 查找原始子树，再创建快照。侧栏只传递 ID。旧行为将过滤后的文件夹副本交给运行器，导致未命中搜索的请求被跳过。 |
| 历史中的任意机密字符串均会消失 | 无字段名的普通文本构成反例。实现覆盖已识别的结构化字段和常见文本赋值。解析失败的 JSON 正文会被丢弃。 |
| 大文件下载在完整写入后替换目标 | 响应流写到目标目录的临时文件。读取、写入或同步错误都在重命名前返回。最终替换遵循目标文件系统的重命名语义。SSE 的预览有固定上限，收到响应头后等待 EOF 或取消。 |

## 回归入口

| 范围 | 属性或回归测试 |
| --- | --- |
| 备份、密码和迁移 | TestEncryptedBackupRestoresAcrossWorkspaceKeys、TestBlobMigrationAndScopedWrites、TestProtectedMigrationAndHistoryPagination |
| 会话与变更隔离 | FuzzSessionTransactions、FuzzRequestScopeIsolation、前端会话增量及外部修改用例 |
| 历史排序、查找、删除和脱敏 | FuzzHistoryIndexTransitions、FuzzRedactRecognizedCredentials、TestRedactionDropsTruncatedJSONAndLookalikeTemplates |
| HTTP 请求 | Cookie 与标准库的差分模糊测试，HTTP→HTTPS 升级、重定向上限、mTLS 隔离、流式保存与 SSE 首个事件回归 |
| 认证与其他协议 | Digest 固定签名向量、AWS payload 与签名范围、NTLM 连接失效测试、gRPC 反射与描述符服务端流 |
| 解析与导出 | FuzzExportedRequestAliases、FuzzMultipartExportBoundaryAndAttachment、FuzzHARPreservesRequests、OpenAPI 引用解析、FuzzRepeatedQueryValuesPreserveBoundaries、FuzzCurlShellQuotingPreservesRequestBody、FuzzGraphQLPreservesIntegerLexemes |
| 变量和批量运行 | FuzzResolveReportsCyclesAndBudget、FuzzInheritedAuthSnapshot、FuzzRunAttachmentPathsStayStable、前端有序执行和取消属性检查 |
| 文件与集合操作 | FuzzHTTPFileRevisionRejectsStaleSave、FuzzDuplicateIsolatesTreeAndRequestRows、TestAtomicStreamRetainsDestinationOnReadFailure |

原生烟测覆盖真实 WebView 的 HTTP 结果、SSE 中途显示与取消、WebSocket 往返、gRPC 反射调用、历史、会话及单实例文件转发。
