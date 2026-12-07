# PostGo 功能清单

PostGo 是一个用 Go + MyGo 编写的跨平台 API 调试客户端，复刻 Postman 的核心工作流。
功能面向本地调试，工作区备份由用户保存在本地。

## 一、跨平台与基础框架

- [x] 使用 MyGo（Go 原生桌面框架，系统 WebView，无 cgo）
- [x] 支持 macOS / Windows / Linux 构建与打包
- [x] 原生窗口：隐藏标题栏、窗口状态记忆、深浅色跟随
- [x] 单实例运行；双击 `.http` / `.rest` 文件用 PostGo 打开
- [x] 本地数据持久化：集合、环境、历史、设置、最近文件、会话恢复
- [x] 加密工作区与事务写入，迁移旧会话和历史
- [x] 密码加密的工作区导出和恢复，支持跨机器迁移
- [x] 数据目录可查看/打开，可设置

## 二、请求管理与编辑

- [x] 集合（Collection）新建、重命名、删除、描述、集合变量
- [x] 文件夹（Folder）多级嵌套、新建、重命名、复制、删除
- [x] 请求新建、打开、重命名、复制、删除、保存、另存
- [x] 集合树拖拽移动（跨集合、跨文件夹、排序）
- [x] 集合/请求搜索过滤
- [x] 请求标签页：多开、切换、未保存标记、关闭、会话恢复
- [x] 历史记录：分页搜索、凭据脱敏、查看响应快照、记录重发上下文、单条删除、清空
- [x] 快捷操作：新建请求、保存、发送、关闭标签页、快捷键帮助

## 三、HTTP 请求能力

- [x] 方法：GET / POST / PUT / PATCH / DELETE / HEAD / OPTIONS
- [x] URL 输入、自动补全 `http://`、环境变量高亮提示
- [x] Query 参数表格：启用/禁用、键值、描述、批量编辑、与 URL 双向同步
- [x] Header 表格：启用/禁用、键值、描述、批量编辑
- [x] Body：
  - [x] none
  - [x] raw（JSON / XML / HTML / Text / JavaScript）+ 语言与 Content-Type 推断
  - [x] x-www-form-urlencoded
  - [x] form-data（文本字段 + 文件字段）
  - [x] binary（选择本地文件发送）
  - [x] GraphQL（query + variables）
- [x] Auth：
  - [x] None
  - [x] Basic（用户名/密码）
  - [x] Bearer Token
  - [x] API Key（Header 或 Query）
  - [x] Digest、NTLM v2、AWS Signature V4
- [x] 请求级设置：超时、跟随重定向、校验 TLS
- [x] 发送中状态、取消发送（AbortSignal 真正中止 Go 请求）
- [x] Cookie Jar：自动收发、加密持久化、按域查看、修改、单条删除与清空
- [x] 自定义 CA 和 mTLS，按 HTTPS 源配置
- [x] 全局设置：默认超时、跟随重定向、TLS 校验、HTTP 代理、主题
- [x] 自动请求头（User-Agent / Accept / Content-Type）
- [x] 响应体大小上限与截断提示
- [x] 大响应直接流式写入文件、SSE 响应实时预览与取消
- [x] WebSocket 文本及二进制收发
- [x] gRPC 一元和服务端流式调用，支持反射或描述符
- [x] 集合和文件夹顺序运行，支持迭代、间隔、取消和结果导出

## 四、响应查看

- [x] 状态码、状态文本、协议、耗时、大小、最终 URL
- [x] 响应正文：Pretty（JSON 语法高亮、格式化）、Raw、Preview
- [x] HTML 预览（沙箱 iframe，不执行脚本）
- [x] 图片预览（PNG/JPEG/GIF/WebP/SVG/BMP/ICO）
- [x] XML 格式化、文本原样显示
- [x] 响应头表格（保留多值）
- [x] 响应 Cookie 表格
- [x] 重定向链路显示
- [x] 复制响应体、保存响应体到文件
- [x] 二进制响应提示与 Base64 保存
- [x] 请求失败时的错误面板（DNS/连接/超时/TLS 等）

## 五、变量与环境

- [x] 环境（Environment）：新建、重命名、编辑变量、删除、激活
- [x] 全局变量（Globals）
- [x] 集合变量（Collection Variables）
- [x] 变量优先级：环境 > 集合 > 全局
- [x] `{{variable}}` 解析（URL、参数、Header、Body、Auth）
- [x] 递归变量解析
- [x] 内置动态变量：`{{$uuid}}`、`{{$timestamp}}`、`{{$isoTimestamp}}`、`{{$randomInt}}`、`{{$randomEmail}}`
- [x] 变量未定义时保持原样并提示
- [x] 环境切换后立即生效
- [x] 按 JSON 指针从响应提取值并保存到环境
- [x] 机密变量遮罩与显式显示

## 六、cURL 导入/导出

- [x] 粘贴 cURL 自动识别并导入（URL 栏粘贴、导入对话框）
- [x] 支持 bash / zsh / Windows CMD 风格：
  - [x] 引号、转义、反斜杠换行、`^` 换行
  - [x] `-X/--request`、`-H/--header`
  - [x] `-d/--data/--data-raw/--data-binary/--data-urlencode`
  - [x] `-F/--form/--form-string`
  - [x] `-u/--user`、`-A/--user-agent`、`-e/--referer`、`-b/--cookie`
  - [x] `--compressed`、`-k/--insecure`、`-L/--location`、`-I/--head`
  - [x] `--url`、`--json`、`-G/--get`、`-T/--upload-file`、`--max-time`
  - [x] 未知参数宽容忽略并提示
- [x] 生成 cURL：多行、Shell 安全引号、可选解析变量、可选包含默认头
- [x] 请求右键/菜单「复制为 cURL」
- [x] 导入结果预览后写入新请求或替换当前请求

## 七、IDEA HTTP Client（.http / .rest）

- [x] 新建、打开、编辑、保存、另存 `.http` 文件
- [x] 最近打开的 `.http` 文件列表
- [x] 语法解析：
  - [x] `###` 分隔多个请求，`### 名称`
  - [x] `# @name`、`# @no-redirect`、`# @timeout`
  - [x] 文件变量 `@name = value`
  - [x] 方法 + URL、URL 跨行 `?` / `&` 续行
  - [x] 请求头（含重复头、续行头）
  - [x] 请求体（JSON / 文本 / 表单）
  - [x] `< file`、`<> file` 请求体文件引用
  - [x] `> {% ... %}` / `> script.js` 响应脚本块（保留但不执行）
  - [x] 注释 `#` 与 `//`
- [x] 编辑器：行号、语法高亮、等宽字体、滚动同步、未保存标记
- [x] 解析请求列表：点击定位、单个运行、全部顺序运行
- [x] 运行结果列表、逐条响应查看
- [x] 文件变量 + 当前环境变量联合解析
- [x] 导入为集合（生成文件夹 + 请求）
- [x] 集合/文件夹/请求导出为 `.http` 文本
- [x] 文件关联：双击 `.http` 用 PostGo 打开；单实例转发

## 八、Postman 兼容

- [x] 导入 Postman Collection v2.1 JSON（文件/粘贴）
- [x] 导入 Postman Environment JSON
- [x] 支持嵌套与空文件夹、Header/Query 禁用项、Body、父级 Auth、集合变量
- [x] 导出 Postman Collection v2.1
- [x] 导出 Postman Environment
- [x] 自动识别集合与环境文件
- [x] 导入 OpenAPI、Swagger、HAR、Insomnia JSON v4
- [x] 导出集合为 OpenAPI 3.1

## 九、界面与体验

- [x] 三栏布局：集合侧栏、请求编辑区、响应区，可拖拽调整宽度/高度
- [x] 深色/浅色/跟随系统主题
- [x] 中文界面，HTTP 术语保留英文
- [x] 方法彩色徽标、状态码彩色徽标
- [x] 右键菜单、拖拽、键盘快捷键
- [x] Toast 通知、确认对话框、输入对话框
- [x] 空状态、加载状态、错误状态
- [x] 响应区可拖拽调整高度
- [x] 会话恢复（标签页、草稿、布局、当前环境）

## 十、工程质量

- [x] Go 单元测试：cURL 解析/生成、.http 解析、变量解析、Postman 导入导出、HTTP 引擎
- [x] `go test -race ./...`、`go vet ./...`、前端回归测试、三平台构建与原生烟测入口
- [x] 构建脚本与 README（macOS/Windows/Linux）
- [x] 示例数据首次启动可用

## 明确不做

- 登录、账号、云同步、团队协作、评论
- 云备份/恢复、工作区分享
- Mock Server、Monitor、API 文档生成
- 脚本沙箱（Pre-request Script / Tests）、Collection Runner 的脚本断言
- 代理抓包、系统级证书管理、OAuth 授权码流程
