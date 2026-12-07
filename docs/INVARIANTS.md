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
| 认证失败的备份无法替换当前数据 | 解密和格式验证发生在替换事务之前。替换事务同时更新配置、会话、Cookie、历史正文和摘要，并校会话 16 MiB 上限与设置边界（超时、最大历史数、最近文件清理）。替换过程中的写入错误由 Bolt 回滚。归档保密性依赖用户密码、scrypt 和 AES-GCM。 |
| 备份恢复不会阻塞在途网络请求，且在途请求不会污染恢复后的历史 | `API.send` 仅在捕获作用域和写历史阶段持有 `workspaceMu.RLock`，网络 I/O 期间释放锁；`RestoreWorkspaceBackup` 在 `workspaceMu.Lock` 下递增 `workspaceGen`，恢复前发出的请求完成后若世代号不匹配则不写入历史。 |
| 元数据更新不影响任何集合与环境实体 | `Store.UpdateMeta` 仅克隆设置、全局变量和最近文件，只重写 `entity-manifest-v1`，不遍历也不重写集合与环境桶。 |
| Cookie 持久化与内存状态一致 | `CookieJar.SetCookies` / `Edit` / `Clear` 均先调用 `save` 落盘，失败时中止而不修改内存 `records` 与 `jar`；删除不存在的 Cookie 不触发无意义写入。 |
| 导出路径不能通过符号链接逃逸到工作区保留文件 | `CheckExportPath` 逐级解析父目录与目标路径的符号链接链（含悬空符号链接），拒绝指向 `postgo.db`、`key-id`、`key-salt`、`postgo.log(.1)`、`workspace.json`、`session.json` 的写入。 |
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
| multipart 边界与正文匹配 | 引擎使用实际编码生成的 Content-Type。导出 .http 时从候选中选取所有启用表项的值都不包含的边界，并将同一值用于头部和各分隔线；解析端对任意 `multipart/form-data; boundary=...` 均按 `formdata` 解析（含纯文本表单）。旧行为会把恰好含固定边界行的普通字段截断，且纯文本表单往返退化为 `raw`。反例：若单行文本字段值本身以 `< ` 开头，`.http` 语法会将其视为文件引用（IDEA HTTP Client 语法固有限制）。 |
| cURL 往返保留带分号的头值、单引号正文续行与 `@`/`<` 表单文本 | 值与字段名先以首个冒号区分。仅在无冒号时识别以分号结尾的空请求头。词法器识别未加引号的续行，单引号内按字节保留。`formdata` 文本值以 `@` 或 `<` 开头时使用 `--form-string` 避免被误认为文件上传；`cmd` 模式对引号前的反斜杠及末尾反斜杠成倍转义。 |
| .http 磁盘修订能防止任意时序的外部并发覆盖 | 在读取并比较修订之后、文件替换之前，另一个进程仍可提交新内容。当前修订检查保护保存前已发生的外部编辑，应用自身的写入由同一把锁串行化。前端重新打开已打开的 `.http` 文件时同步刷新 `diskRevision`，避免陈旧修订误报。 |
| GraphQL 和响应字段提取保留大整数的原始精度；模板 URL 解析后不破坏查询/片段边界 | 两个入口均保留原始 JSON token，数值不经过浮点转换。`query.Build` 先独立转义字段值，并在解析 `base` 模板后重新拆分解析产物中的 `?` 与 `#`，避免 `{{endpoint}}` 含查询或片段时产生双 `?` 或片段后追加参数。 |
| OpenAPI JSON 保留合法控制字符、原始数字 token 并限制嵌套深度 | 合法 JSON 由原始 token 读取器解析，数字保存为独立 JSON 值，嵌套深度上限 256 层以防止栈溢出。YAML 使用其相应解析器。旧行为把合法 JSON 示例中的 U+007F 交给 YAML 拒绝，复现样本保存在模糊测试语料库。 |
| 过滤侧栏不改变运行计划 | 运行器根据活跃集合和文件夹 ID 查找原始子树，再创建快照。侧栏只传递 ID。旧行为将过滤后的文件夹副本交给运行器，导致未命中搜索的请求被跳过。 |
| 历史中的任意机密字符串均会消失 | 无字段名的普通文本构成反例。实现覆盖已识别的结构化字段（含 `curl-data`、`GraphQL.Query`、未标注 MIME 的 XML 以及逗号/括号分隔文本赋值）与响应头/Cookie/文本类二进制响应，且响应侧脱敏同样置位 `entry.Redacted`。解析失败的 JSON 正文会被丢弃。 |
| 大文件下载在完整写入后替换目标；SSE 截断判定不受非法 UTF-8 影响 | 响应流在收到响应头后停止请求超时计时器，写入目标目录临时文件，仅在读取、写入与同步全部成功后重命名替换。SSE 预览由独立 `truncated` 标志记录实际丢弃字节，避免非法 UTF-8 替换字符（1 字节→3 字节 `U+FFFD`）导致 `Size <= len(Body)` 漏判。 |

## 回归入口

| 范围 | 属性或回归测试 |
| --- | --- |
| 备份、密码和迁移 | TestEncryptedBackupRestoresAcrossWorkspaceKeys、TestRestoreBackupClampsBoundsAndRejectsOversizedSession、TestBlobMigrationAndScopedWrites、FuzzUpdateMetaPreservesEntities、FuzzCheckExportPathRejectsWorkspaceFiles |
| 会话与变更隔离 | FuzzSessionTransactions、FuzzRequestScopeIsolation、前端会话增量/删除及外部修改用例 |
| 历史排序、查找、删除和脱敏 | FuzzHistoryIndexTransitions、FuzzRedactRecognizedCredentials、FuzzRedactAllBodyAndResponseShapes、TestRedactionDropsTruncatedJSONAndLookalikeTemplates |
| HTTP 请求 | Cookie 与标准库的差分模糊测试、TestCookieJarEditCaseInsensitiveAndSaveRollback、FuzzOriginAndCookieRedirectPolicy、FuzzEventStreamUTF8AndTruncation、重定向上限与 mTLS 隔离 |
| 认证与其他协议 | Digest 固定签名向量与 FuzzDigestChallengeParsing、AWS payload 与签名范围、NTLM 连接失效测试、gRPC 反射（含传递依赖）与描述符服务端流 |
| 解析与导出 | FuzzExportedRequestAliases、FuzzMultipartExportBoundaryAndAttachment、FuzzHTTPFileBodyVarsIsolationAndFormDataRoundTrip、FuzzHARPreservesRequests、FuzzOpenAPIDepthAndAuth、FuzzHARParamsWithTextAndInsomniaDeepMerge、FuzzRepeatedQueryValuesPreserveBoundaries、FuzzBuildWithResolvedBaseQueryAndFragment、FuzzCurlShellQuotingPreservesRequestBody、FuzzCurlFormStringAndCmdQuoting、FuzzPostmanSchemaVariantsAndRoundTrip、FuzzGraphQLPreservesIntegerLexemes |
| 变量和批量运行 | FuzzResolveReportsCyclesAndBudget、FuzzInheritedAuthSnapshot、FuzzRunAttachmentPathsStayStable、FuzzJSONPointerExtraction、前端 URL 往返与有序执行/取消属性检查 |
| 文件与集合操作 | FuzzHTTPFileRevisionRejectsStaleSave、FuzzDuplicateIsolatesTreeAndRequestRows、FuzzMoveItemPreservesTreeAndAcyclicity、TestAtomicStreamRetainsDestinationOnReadFailure |

原生烟测覆盖真实 WebView 的 HTTP 结果、SSE 中途显示与取消、WebSocket 往返、gRPC 反射调用、历史、会话及单实例文件转发。
