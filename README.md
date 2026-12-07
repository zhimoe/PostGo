# PostGo

用 Go + [MyGo](https://github.com/egoist/mygo) 编写的跨平台 API 调试客户端。PostGo 使用系统 WebView 显示界面，后端和 HTTP 引擎都是纯 Go，无 cgo、无 Electron，可打包成 macOS、Windows、Linux 原生应用。

![Go](https://img.shields.io/badge/Go-1.27+-00ADD8) ![Platform](https://img.shields.io/badge/平台-macOS%20%7C%20Windows%20%7C%20Linux-4f7cff)

## 功能

- **请求管理**：集合、嵌套文件夹、请求的增删改查、复制、拖拽移动；多标签页；未保存标记；会话自动恢复。
- **HTTP 请求**：GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS；Query、Header 表格与批量编辑；raw JSON/XML/HTML/JS/Text、x-www-form-urlencoded、form-data（文件）、binary、GraphQL；Basic、Bearer、API Key、Digest、NTLM v2 和 AWS SigV4 认证。
- **HTTP 设置**：全局与单请求超时、跟随重定向、TLS 证书校验、HTTP 代理、Cookie Jar。
- **响应查看**：状态码、协议、耗时、大小、最终 URL、重定向链路；JSON 高亮与格式化、XML 格式化、Raw、HTML 沙箱预览、图片预览；响应头与 Cookie；复制/保存响应体。
- **变量**：环境、集合变量、全局变量、文件变量；优先级为文件 > 环境 > 集合 > 全局；支持 `{{$uuid}}`、`{{$timestamp}}`、`{{$randomInt}}` 等动态变量；URL 中的变量会显示解析结果。
- **cURL**：粘贴导入（Bash/zsh/Windows CMD/PowerShell 风格），支持常见 `-X/-H/-d/-F/-u/-b/-L/-k/--max-time/--json/-G/-T` 等参数；复制为 cURL；可选解析变量、包含默认头。
- **IDEA HTTP Client**：编辑运行 `.http` / `.rest` 文件；`###` 分节、`# @name`、`@var = value`、`{{var}}`、URL 续行、`< file` 请求体、`> {% ... %}` 响应脚本保留但不执行；行号、语法高亮、单请求/全部运行、结果列表、导入集合、导出 `.http`、文件关联与单实例打开。
- **Postman 兼容**：导入/导出 Collection v2.1、Environment，支持 Postman「Export Data」JSON；嵌套与空文件夹、父级鉴权继承、禁用项、Body、集合变量。
- **批量运行与迁移**：顺序运行集合或文件夹，支持迭代、间隔、取消和结果 JSON 导出。可导入 OpenAPI 3.x、Swagger 2.0、HAR 和 Insomnia JSON v4，并将集合导出为 OpenAPI 3.1。
- **长连接与传输**：请求菜单中的「发送并保存响应」可将响应直接写到磁盘。SSE 在请求标签页实时显示，可随时取消。设置中可以按 HTTPS 源配置自定义 CA、mTLS 客户端证书和私钥。
- **协议工具**：WebSocket 支持自定义握手请求头、子协议、文本与 Base64 二进制消息。gRPC 支持一元和服务端流式调用，接受服务反射或 protobuf 描述符。
- **本地数据**：持久化 Cookie，可按域查看、修改或删除。支持密码加密的工作区备份、跨设备恢复、从 JSON 响应保存环境变量，以及机密变量遮罩。
- **其他**：历史记录、搜索、深色/浅色/跟随系统主题、自定义无边框标题栏、窗口尺寸记忆、本地数据目录。

完整功能清单见 [docs/CHECKLIST.md](docs/CHECKLIST.md)。

## 开发

需要 Go 1.27+。前端是原生 ES Modules，无需 Node/Bun；资源通过 `go:embed` 嵌入二进制。

```sh
go run .
```

前端调试可以打开系统 WebView 的 Web Inspector（开发构建中右键页面 → Inspect Element）。

## 构建

```sh
# 当前平台
go tool mygo build

# 指定平台（可逗号分隔多个）
go tool mygo build -platform darwin/arm64,windows/amd64,linux/amd64

# 或使用脚本
./scripts/build.sh
```

运行环境：macOS 13+；Windows 10/11（需要 WebView2 Runtime，Windows 11 自带）；Linux 需要 GTK 3 和 WebKitGTK 4.1（`libwebkit2gtk-4.1-0`），生成的 `.deb` / `.rpm` 已声明依赖。

产物在 `build/<os>-<arch>/`：

| 平台 | 产物 |
| --- | --- |
| macOS | `PostGo.app`、`postgo-0.1.0-<arch>.dmg`（ad hoc 签名，未公证） |
| Windows | `PostGo.exe`，安装了 NSIS 时还会生成安装包 |
| Linux | 可执行文件、`.desktop`、图标、`install.sh`、`.deb`、`.rpm`、`.tar.gz`、`PKGBUILD` |

Windows 安装包需要在本机安装 NSIS（`makensis`）；没有时仍会生成可直接运行的 `PostGo.exe`。

## 快捷键

| 操作 | macOS | Windows / Linux |
| --- | --- | --- |
| 发送当前请求 / 运行 .http 光标处请求 | ⌘ + Enter | Ctrl + Enter |
| 保存请求或 .http 文件 | ⌘ + S | Ctrl + S |
| 新建请求 | ⌘ + N | Ctrl + N |
| 新建 .http 文件 | ⌘ + Shift + N | Ctrl + Shift + N |
| 打开 .http 文件 | ⌘ + O | Ctrl + O |
| 聚焦侧栏搜索 | ⌘ + K | Ctrl + K |
| 关闭标签页 | ⌘ + W | Ctrl + W |
| 设置 | ⌘ + , | Ctrl + , |

## 数据

所有数据保存在本机，不经过任何服务器：

- macOS：`~/Library/Application Support/PostGo`
- Windows：`%AppData%\PostGo`
- Linux：`~/.config/PostGo`

本地目录包含 `postgo.db`、`key-id`、诊断日志 `postgo.log` 和示例文件 `examples/demo.http`。数据库记录以 AES-GCM 加密，集合、环境和会话标签页按实体存储。工作区密钥默认由 macOS 钥匙串、Windows 凭据管理器或 Linux Secret Service 保存。

在「设置 → 数据」导出密码加密的工作区备份。备份包含集合、环境、设置、历史、Cookie、TLS 配置和会话。外部 .http 文件和请求附件保留原路径，迁移时需单独复制。备份上限为 256 MiB，恢复会替换目标工作区。备份密码应与归档分开保存。

如果系统凭据库不可用，可以为新数据目录设置 `POSTGO_WORKSPACE_PASSWORD_FILE`，值为一个权限受限的密码文件路径。程序读入至少 12 字节的密码，用 scrypt 和目录内的 `key-salt` 派生密钥。使用系统凭据库的旧工作区可通过备份迁移到新数据目录。

旧版 `workspace.json` 和 `session.json` 会在首次启动时迁移，迁移提交后清理来源文件。用 `POSTGO_DATA_DIR` 可以指定独立数据目录。用户打开和导出的 `.http`、Postman JSON 等文件仍是普通文件。

打开或解析请求只记录附件路径。发送时应用会确认文件清单，再读取附件。历史脱敏覆盖识别到的凭据字段，任意正文内容仍可能包含敏感数据。可用请求设置中的「发送后记录到历史」控制保存。`.http` 请求从原标签或文件读取当前变量。

动态变量在每个出现位置独立求值。需要多个位置共享一个值时，先将它保存成普通变量。SSE 在收到响应头后保持连接直至结束或取消，界面最多保留 256 KiB 预览。使用「发送并保存响应」保存大响应时，整个响应采用流式文件写入。

标题栏「协议工具」可打开 WebSocket 和 gRPC。gRPC 地址使用 `http://` 或 `https://`，方法填写完整服务名和方法名，例如 `demo.Greeter/SayHello`。关闭服务反射时，选择包含依赖的 `.protoset` 文件。WebSocket 使用工作区 HTTP 代理及 TLS 配置，gRPC 走直连并使用相同 HTTPS 源的 TLS 配置。

Digest 支持 MD5、SHA-256、SHA-512/256、对应的 session 变体及 `qop=auth`。NTLM v2 使用显式用户名和密码，域用户名可填写 `DOMAIN\username`。AWS SigV4 的区域和服务可使用变量。机密变量在界面默认遮罩，Postman 明文导出仍可包含它们的实际值。

## 测试

```sh
go test ./...
go vet ./...
node --test scripts/test-frontend.mjs
python3 scripts/check-invariants.py
python3 scripts/native-smoke.py
GOOS=linux go build ./...
GOOS=windows go build ./...
```

单元测试覆盖：cURL 解析/生成、`.http` 解析/生成、变量解析、Postman 导入导出、HTTP 引擎（表单、multipart、重定向、Cookie、TLS、超时、取消）、存储与会话、API 集合/环境/历史/Cookie。

原生烟测使用独立数据目录和本地夹具，验证真实 WebView、HTTP、SSE、WebSocket、gRPC、历史、会话、窗口关闭和单实例文件转发。Linux 无图形桌面的环境可通过 `xvfb-run -a python3 scripts/native-smoke.py` 运行。GitHub Actions 为三个平台提供构建和回归检查，以及手动启动的原生烟测。提交边界、会话和请求策略的证明与反例见 [docs/INVARIANTS.md](docs/INVARIANTS.md)。

| 兼容范围 | 行为 |
| --- | --- |
| Postman Collection v2.1 | 保留 Basic、Bearer、API Key、Digest、NTLM v2、AWS SigV4、显式 No Auth 和父级继承。无法识别的鉴权类型会在导入时提示。 |
| cURL | 表单、上传及读取文件的参数会保留引用。需要本地文件内容转换的请求可能无法导出到其他格式，界面会提示。 |
| IntelliJ `.http` / `.rest` | 支持内联正文、本地文件引用和常用请求指令。响应脚本保留在源文件中。 |
| OpenAPI / Swagger | 导入常用 HTTP 操作、参数、正文示例和部分鉴权。解析本地引用。相对服务地址通过集合变量设置。导出 OpenAPI 3.1 会省略已识别的凭据值，并报告同路径同方法的冲突。 |
| HAR | 导入请求头、查询参数与已捕获的请求正文。需要重新选取本地附件。 |
| Insomnia JSON v4 | 导入工作区、嵌套文件夹、环境变量和常用 HTTP 请求。附件保留原路径。 |
