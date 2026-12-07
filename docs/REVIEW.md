# PostGo 项目评审报告

评审日期：2026-12-04
评审范围：全部 Go 后端（main 包 + internal/*）、前端（web/）、测试与 CI
评审基线：`go test ./...` 全部通过

## 总体评价

工程质量整体不错：internal 包划分清晰（engine / store / vars / curl / httpfile / postman 职责单一）、核心路径有测试覆盖、安全上有 CSP、iframe 沙箱、历史凭据脱敏、keyring + AES-GCM 加密、附件发送前确认、跨源重定向剥离敏感头、用户文件 0600 + 原子写入。

但作为"复刻 Postman 核心工作流"的客户端，存在若干结构性架构隐患、一批具体缺陷，以及几块明显的能力缺口。

---

## 一、架构问题（按严重程度排序）

### 1.1 单 blob 持久化 + 全量深拷贝：所有写操作都是 O(整个工作区)

- `store.Update` 每次执行都 `CloneWorkspace` 深拷贝整个工作区 → 全量 JSON 序列化 → AES-GCM 加密 → 整体重写进 bbolt 单个 key（`internal/store/store.go:201-221`）。重命名一个请求、拖动一个文件夹，都要重写全部集合。
- 读路径同样：`Configuration()` 每次全量深拷贝（`internal/store/store.go:187-191`）。而 `Send` 的 `captureScope`（`api_run.go:37-56`）每次发送都调它——只为读几个环境变量和设置，却克隆了全部集合；`Auth=inherit` 时 `resolveRequestAuth`（`api_run.go:130-136`）再克隆一次。
- 会话保存同理：前端每次编辑防抖 450ms 后全量 `JSON.stringify` 所有标签页（`web/app.js:35-80`），Go 侧整体加密写入 + bbolt fsync（`internal/store/store.go:299-303`）。十几个带大 body 的标签页意味着每次输入停顿都写几 MB 并 fsync。
- 后果：集合规模到几千个请求后，每次发送、每次编辑、每次拖拽都会明显变慢，且随数据量线性恶化。
- 建议方向：按实体分 key 存储（collection / environment / session 各自独立 key 或 bucket），读取提供按需访问器（如 `CollectionVars(id)`、`Settings()`），避免整存整取。

### 1.2 历史子系统全是 O(n) 解密扫描

- 历史搜索逐条解密全部摘要（`internal/store/history.go:64-105`），前端每按一个键（防抖 220ms）就全扫一遍；按 ID 删除/查找也是全表解密扫描（`internal/store/history.go:118-130`）。MaxHistory 上限（默认 200、最大 2000）兜底所以不会失控，但 2000 条 × 每次按键全扫是可感知的卡顿。
- `main.go:59` 用 `st.Snapshot().Settings.Theme` 取主题——`Snapshot()` 会把全部历史**含响应正文**解密反序列化一遍（`internal/store/store.go:194-198`）只为读一个枚举值。历史满时启动白白解密约 20 MB。应改用 `Configuration()`。

### 1.3 响应处理全量进内存，无流式

`engine.Send` 一次性 `io.ReadAll` 最多 32 MB（`internal/engine/engine.go:264-272`），二进制再 base64（体积 +33%）经 JSON bridge 推给 WebView——一个 32 MB 二进制响应会变成 40 MB+ 的字符串跨进程传输并塞进 DOM。没有流式读取、没有"直接存盘"通道；这也直接导致 SSE / 长连接响应必然挂到超时（见功能缺失）。

### 1.4 main 包与前端 app.js 均为 god-object

- 桥接服务、文件对话框、导入导出、运行上下文、窗口生命周期全堆在 main 包三个文件约 1450 行里（`api.go` 936 行）。internal 层很干净，但服务层没有自己的包，无法独立测试与复用。
- 前端 `web/app.js` 1574 行，集中式 `actions` 对象 + 全量重渲染；约 7000 行无框架原生 JS 已接近可维护性边界，且 JS 侧无 TypeScript / 静态检查，仅有 `scripts/test-frontend.mjs` 的少量单测。

### 1.5 数据耐久性存在单点

工作区密钥只存在系统 keyring（`internal/store/codec.go:32-74`）。keyring 不可用（Linux 无 Secret Service、换机、重装系统、钥匙串损坏）= 应用无法启动，且数据**永久不可恢复**。项目又明确"不做备份/导出"，两者叠加意味着用户没有任何自救手段。至少需要"导出/恢复加密工作区"或明文导出全部集合的逃生舱。

---

## 二、具体缺陷与风险

### 正确性

| # | 缺陷 | 位置 | 说明 |
| --- | --- | --- | --- |
| 1 | Cookie Jar 跨源即断 | `internal/engine/engine.go:438-454` | `originJar` 只允许与初始请求完全同 scheme+host+port 的跳转携带/写入 cookie。`http://x.com → https://x.com` 这种最常见的跳转也算跨源，登录态直接丢失，会弄断真实 SSO 流程 |
| 2 | Cookie Jar 不持久 | `main.go:61` | `engine.NewJar()` 纯内存，重启即清空；UI 只能按当前 URL 查看和整体清空，不能按域管理、编辑或删除单个 cookie |
| 3 | 重定向超 10 次只拿到错误 | `internal/engine/engine.go:238-240` | 用户拿不到最后一跳响应和已走过的重定向链路 |
| 4 | 脱敏只覆盖 JSON body | `internal/model/credentials.go:88-93,162-172` | `redactJSON` 只处理 `{`/`[` 开头的文本；XML、表单文本、纯文本里的 password/token 会原样留在加密历史中（请求与响应两侧同）。README 的"凭据脱敏"表述偏强 |
| 5 | 动态变量逐处独立求值 | `internal/vars/vars.go:57-86` | URL 和 body 里两个 `{{$timestamp}}` 可能差 1 秒，`{{$uuid}}` 必然不同。与 Postman 行为一致，但做签名类请求时容易踩坑，文档未说明 |
| 6 | 导出 .http 的 `# @name` 冲突 | `internal/httpfile/httpfile.go:672-687` | `slug()` 把非 ASCII 字符全部抹掉，中文命名的请求导出后 @name 全部退化为 `request` 并重复 |
| 7 | 会话超 16 MB 后静默失守 | `api.go:66-71`、`web/app.js:73-76` | `SaveSession` 拒绝后只 toast 一次，之后草稿实际不再保存，无持续提示 |
| 8 | 死代码与小泄漏 | `api.go:95-98`、`api_run.go:25-35` | `API.History()` 前端已无人调用；`a.runs` 在 WebView 崩溃时残留（量小） |
| 9 | 诊断能力弱 | `api.go:845-850`、`api.go:556-559` | 历史中的错误被刻意抹成"请求失败，重新发送可查看诊断详情"，但打包后的应用没有日志文件，`API.Log` 写到 stderr 用户不可见，问题排查基本靠猜 |

### 安全面（已采取措施之外的遗留项）

- 附件确认机制（`api_run.go:79-128` 的 resolveAttachments + ApprovedFiles 清单比对）设计良好，但确认与发送之间若变量变化导致路径变化，会反复要求确认，无缓存。
- keyring 不可用即拒绝启动，无降级模式（无头 Linux、WSL 环境直接不可用），仅有 `POSTGO_DATA_DIR` 可指定目录、不能绕过加密。
- 前端 CSP 严格（`web/index.html:6`）、HTML 预览 iframe 全沙箱、JSON 高亮先转义（`web/js/dom.js:374-393`），XSS 面控制良好；残余风险主要在 bridge 暴露的全部 API 方法依赖"CSP 不被绕过"这一前提。

---

## 三、重大功能缺失

按对"Postman 替代品"定位的影响排序：

1. **无脚本能力（Pre-request / Test）**——README 明确不做，但这是最大的工作流差距：无法计算 HMAC / AWS 签名，无法从响应提取 token 供后续请求使用。动态变量只能覆盖极小部分场景。可考虑"响应提取变量到环境"这类无沙箱折中方案。
2. **无 Collection Runner**——不能顺序批量执行文件夹/集合（迭代次数、间隔、数据文件、结果汇总导出）。只有 .http 的"全部运行"。
3. **无流式 / SSE / WebSocket / gRPC**——SSE 接口必然挂到超时（见架构问题 1.3）；这是现代 API 调试的硬需求。
4. **认证体系太薄**——仅 Basic / Bearer / API Key。缺 Digest、NTLM、AWS SigV4、**mTLS 客户端证书**（企业内网 API 刚需，engine 完全没有 client certificate 支持）、自定义 CA。
5. **导入导出格式单一**——无 OpenAPI / Swagger、HAR、Insomnia 导入，无 OpenAPI 导出，从现有工具迁移成本高。
6. **无工作区级导出 / 备份 / 迁移**——与 keyring 单点叠加构成数据耐久性风险（见 1.5）。
7. **Cookie 管理弱**——无持久化、无按域管理、无单条编辑删除（见缺陷 1、2）。
8. **较小缺口**——代码生成只有 cURL（无 Python / JS / Go）；GraphQL 无 schema 内省与自动补全；变量无 secret 掩码显示；响应无内容搜索 / diff；无每请求代理设置；单窗口。

---

## 四、建议优先级

| 优先级 | 事项 |
| --- | --- |
| P0（数据安全/可用性） | 工作区导出/恢复逃生舱；Cookie jar 持久化；放宽 `originJar`（至少允许 http→https 同主机跳转携带 cookie） |
| P1（性能架构） | 存储层按实体分 key；`Send` 路径去掉全量 `Configuration()` 克隆；`main.go` 启动改用 `Configuration()` 取主题；会话增量保存 |
| P2（能力补齐） | 响应流式化与"大响应直接存盘"；mTLS 客户端证书；Collection Runner；OpenAPI / HAR 导入 |
| P3（打磨） | 历史搜索索引；应用日志文件；.http 导出 slug 冲突修复；清理死代码（`API.History`）；补充 README 中动态变量逐处求值的说明 |

---

## 附：评审中确认做得好的地方

- internal 包职责单一、依赖方向干净（engine 不依赖 store，model 无逻辑依赖）。
- 历史凭据脱敏（结构化识别 + 模板保留）设计细致，重发时按 ID 回连当前凭据。
- 附件"先列清单、确认后发送"的机制有效防止恶意 .http 文件读取本地敏感文件。
- 跨源重定向剥离 Authorization/Cookie/自定义 API Key 并清 Referer。
- 写文件统一 0600 + 原子替换（`internal/store/store.go:306-329`）；.http 保存带磁盘修订版本检查防外部覆盖。
- 测试覆盖 cURL / .http / Postman / 变量 / 引擎 / 存储 / API 层，`go test -race`、三平台 CI、原生烟测齐备。
