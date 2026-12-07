已经把后端全部包、前端主要文件、测试和 CI 都看完了（go test ./... 全绿）。下面是完整评审。

   总体评价

   工程质量整体不错：internal 包划分清晰（engine/store/vars/curl/httpfile/postman 职责单一）、测试覆盖核心路径、安全上有 CSP、iframe 沙箱、历史脱敏、keyring+AES-GCM、附件
   发送前确认、重定向剥离敏感头。但作为"复刻 Postman 核心工作流"的客户端，存在几个结构性架构隐患和几块明显的能力缺口。

   一、架构问题（按严重程度）

   1. 单 blob 持久化 + 全量深拷贝，所有写操作都是 O（整个工作区）

   • store.Update 每次都 CloneWorkspace 深拷贝整个工作区、全量 JSON 序列化、AES-GCM 加密、整体重写进 bbolt 单个 key（internal/store/store.go:201-221）。重命名一个请求、拖
     动一个文件夹，都要重写全部集合。
   • 读路径同样：Configuration() 每次全量深拷贝（store.go:187）。而 Send 的 captureScope（api_run.go:37）每次发送都调它——只为读几个环境变量，却克隆了全部集合；Auth=inherit
     时 resolveRequestAuth 再克隆一次。集合大到几千个请求后，每次发送和每次编辑都会明显变慢。
   • 会话保存同理：前端每次编辑防抖 450ms 后全量 JSON.stringify 所有标签页（app.js:35-80），Go 侧整体加密写入 + bbolt fsync（store.go:299）。十几个带大 body 的标签页意味着
     每次停顿都写几 MB 并 fsync。
   • 正确做法：按实体分 key 存储（collection/env/session 各自独立），读取提供按需访问器（如 CollectionVars(id)），而不是整存整取。

   2. 历史子系统全是 O(n) 解密扫描

   • 历史搜索逐条解密全部摘要（store/history.go:64-105，每次按键都跑一遍）；按 ID 删除/查找也是全表解密扫描（history.go:118-130）。有 MaxHistory 上限兜底所以不至于崩，但
     2000 条上限 × 每次按键全扫，是会感知到的卡顿。
   • 另外 main.go:59 用 st.Snapshot().Settings.Theme 取主题——Snapshot() 会把全部历史含响应正文解密反序列化一遍（store.go:194-198），仅为了读一个枚举值。历史满时启动白白解
     密约 20MB。

   3. 响应处理全量进内存，无流式

   engine.Send 一次性 io.ReadAll 最多 32MB（engine.go:264-272），二进制再 base64（+33%）经 JSON bridge 推给 WebView——一个 32MB 二进制响应会变成 40MB+ 的字符串跨进程传输并
   塞进 DOM。没有流式读取、没有"直接存盘"通道，也导致 SSE/长连接响应必然挂到超时（见功能缺失）。

   4. main 包是 god-object

   桥接服务、文件对话框、导入导出、运行上下文、窗口生命周期全堆在 main 包三个文件约 1450 行里（api.go 936 行）。internal 层很干净，但服务层没有自己的包，无法独立测试和复用
   。前端同样：app.js 1574 行的集中式 actions 对象 + 全量重渲染，7000 行无框架原生 JS 已接近可维护性边界，且 JS 侧无 TypeScript/静态检查。

   5. 数据耐久性设计有单点

   工作区密钥只存在系统 keyring（codec.go:32-74），keyring 不可用（Linux 无 Secret Service、换机、重装系统、钥匙串损坏）= 应用无法启动且数据永久不可恢复。项目又明确"不做备
   份/导出"，两者叠加意味着用户没有任何自救手段。至少应提供"导出加密工作区 + 恢复"或明文导出全部集合的逃生舱。

   二、具体缺陷与风险

   二、具体缺陷与风险

   正确性：
   1. Cookie Jar 跨源即断：originJar（engine.go:438-454）只允许与初始请求完全同 scheme+host+port 的跳转携带/写入 cookie。http://x.com → https://x.com 这类最常见的跳转也算
      跨源，登录态直接丢——这比浏览器/Postman 严格得多，会弄断真实 SSO 流程。
   2. Cookie Jar 不持久：engine.NewJar() 纯内存（main.go:61），重启即清空，也无法查看全部域名、编辑或删除单个 cookie。
   3. 重定向超过 10 次时用户只拿到错误，拿不到最后一跳响应和已走过的链路（engine.go:238-240）。
   4. 脱敏只覆盖 JSON body：redactJSON 只处理 {/[ 开头的文本（model/credentials.go:162-172），XML、表单文本、纯文本里的 password/token 会原样留在加密历史里；响应 side 同样
      。属于设计内的残留风险，但 README 的"凭据脱敏"说法偏强。
   5. 动态变量逐处独立求值：URL 和 body 里两个 {{$timestamp}} 可能差 1 秒，{{$uuid}} 必然不同。与 Postman 行为一致，但做签名类请求时容易踩坑，值得在文档里写明。
   6. 导出 .http 的 # @name 冲突：slug() 把非 ASCII 名称全部抹成 request（httpfile.go:672-687），中文命名的请求导出后 @name 全部重复。
   7. 会话超 16MB 后静默失守：SaveSession 拒绝后只 toast 一次（app.js:73-76），之后用户的草稿实际不再被保存，没有任何持续提示。
   8. 小问题：API.History()（api.go:95）前端已无人调用，是死接口；a.runs 在 WebView 崩溃时残留（量小）；历史里错误详情被刻意抹成"请求失败"但打包后的应用没有日志文件
      ，API.Log 写到 stderr 用户看不到，售后诊断基本靠猜。

   安全面（已做的不重复，列遗留）：
   • 附件确认机制（resolveAttachments + ApprovedFiles）是好的，但确认与发送之间变量若变化会反复弹确认，无缓存。
   • keyring 不可用即拒启动，无降级模式（无头 Linux、WSL 直接不可用）。

   三、重大功能缺失

   按对"Postman 替代品"定位的影响排序：

   1. 无脚本能力（Pre-request/Test）——README 明确不做，但这是最大的工作流差距：无法算 HMAC/AWS 签名、无法从响应提取 token 供下一请求使用。动态变量只能覆盖极小部分。至少值
      得考虑"响应提取变量到环境"这种无沙箱的折中。
   2. 无 Collection Runner——不能顺序批量跑一个文件夹/集合（迭代、间隔、结果汇总导出）。只有 .http 的"全部运行"，且结果不落历史外的任何地方。
   3. 无流式/SSE/WebSocket/gRPC——SSE 接口必挂到超时；这是现代 API 调试的硬需求。
   4. 认证体系太薄：只有 Basic/Bearer/API Key。缺 Digest、NTLM、AWS SigV4、mTLS 客户端证书（企业内网 API 刚需，engine 完全没有 client cert 支持）、自定义 CA。
   5. 导入导出格式单一：无 OpenAPI/Swagger、HAR、Insomnia 导入，无 OpenAPI 导出。从现有工具迁移成本高。
   6. 无工作区级导出/备份/迁移（见架构问题 5）。
   7. Cookie 管理弱：无持久化、无按域管理、无单条编辑删除（见缺陷 1、2）。
   8. 较小缺口：代码生成只有 cURL（无 Python/JS/Go）；GraphQL 无 schema 内省；变量无 secret 掩码显示；无响应内容搜索/diff；无每请求代理；单窗口。

   建议优先级

   • P0（数据安全/可用性）：工作区导出/恢复逃生舱；Cookie jar 持久化 + 放宽 originJar（至少允许 http→https 同主机）。
   • P1（性能架构）：存储按实体分 key、Send 路径去掉全量 Configuration() 克隆、main.go 启动改用 Configuration() 取主题、会话增量保存。
   • P2（能力补齐）：响应流式化与"大响应直接存盘"；mTLS/客户端证书；Collection Runner；OpenAPI/HAR 导入。
   • P3（打磨）：历史搜索索引、应用日志文件、.http 导出 slug 冲突、死代码清理（API.History）。

