# mypc-mcp

跨平台纯 Go（`CGO_ENABLED=0`）本地电脑操作 MCP Server，工具设计对齐 [pi](https://github.com/earendil-works/pi) 的极简哲学，并在 npm 生态通过「主包 + 平台 `optionalDependencies` 子包」按需自动分发。

## 特性

- **零原生工具依赖（默认）**：内置纯 Go Bash 解释器（`mvdan.cc/sh/v3`）、并发 `.gitignore` 感知检索（`gocodewalker` + `doublestar`）、Myers 统一 diff（`go-udiff`）及图片缩放读取。
- **开箱即用跨平台**：自动为 `linux-x64`、`linux-arm64`、`darwin-x64`、`darwin-arm64`、`win32-x64`、`win32-arm64` 安装对应静态二进制，无需本地安装 Go、`rg` 或 `fd`。
- **多对话隔离的持久化 Workspace**：通过类似浏览器标签页 ID 的 `workspace` 句柄管理多个工作目录，持久化保存到本地配置文件，多对话并发调用互不串台。
- **按 MCP 规范引导优先使用**：通过 `InitializeResult.instructions`、`ToolAnnotations` 与 `use-mypc-tools` Prompt 提示 Agent 在操作本地文件与命令时优先调用 `mypc-mcp` 工具。

## 快速接入

### 1. stdio 模式（本地 MCP 客户端推荐）

大多数桌面 / IDE 客户端（Cursor、Claude Desktop、Cherry Studio 等）只需配置一次即可全局通用：

```json
{
  "mcpServers": {
    "mypc": {
      "command": "npx",
      "args": ["-y", "mypc-mcp"]
    }
  }
}
```

使用 `pnpm`：

```json
{
  "mcpServers": {
    "mypc": {
      "command": "pnpm",
      "args": ["dlx", "mypc-mcp"]
    }
  }
}
```

### 2. 只读模式

仅开放读取、搜索与工作区查看权限，禁用写文件与命令执行：

```json
{
  "mcpServers": {
    "mypc-ro": {
      "command": "npx",
      "args": ["-y", "mypc-mcp", "--tools", "workspace,read,grep,find,ls"]
    }
  }
}
```

### 3. Streamable HTTP 模式

```bash
npx -y mypc-mcp --http 127.0.0.1:8080 --token your-secret-token
```

服务监听在 `http://127.0.0.1:8080/mcp`；若指定 `--token`，请求需携带 `Authorization: Bearer your-secret-token`。

## 工具列表（默认全部开启）

| 工具 | 作用 | 关键参数 | 输出与截断规则 |
| :--- | :--- | :--- | :--- |
| `workspace` | 打开、列出、关闭工作区句柄 | `action` (`open`/`list`/`close`), `path`, `id` | 自动生成基于目录名的短 ID（重名追加 `-2`） |
| `read` | 读取文本或图片（自动缩放超大图） | `path`, `workspace`, `offset`, `limit` | 上限 2000 行 / 50KB，附 `offset` 续读提示 |
| `write` | 创建或整文件覆写（自动建父目录） | `path`, `content`, `workspace` | 原子写入并保留原文件权限 |
| `edit` | 精确块替换（支持模糊容错与批量） | `path`, `edits[]` / `oldText`+`newText`, `workspace` | 保留 BOM 与 CRLF/LF，返回 unified diff |
| `bash` | 执行 Shell 命令（支持管道、超时） | `command`, `workspace`, `cwd`, `timeout` (秒) | 保留末尾 2000 行 / 50KB，完整输出落盘临时日志 |
| `grep` | 按正则或字面量检索内容（尊重 `.gitignore`） | `pattern`, `workspace`, `path`, `glob`, `ignoreCase`, `literal`, `context`, `limit` | 默认最多 100 匹配 / 50KB，单行上限 500 字符 |
| `find` | 按 glob 查找文件与目录（尊重 `.gitignore`） | `pattern`, `workspace`, `path`, `limit` | 默认最多 1000 条 / 50KB，支持智能大小写 |
| `ls` | 列出目录内容（含隐藏文件） | `workspace`, `path`, `limit` | 字母序排列，目录带 `/` 后缀，默认 500 条 / 50KB |

## Workspace 工作目录机制

为避免桌面端全局配置时随机落脚目录或并发对话互相覆盖 `cwd`，`mypc-mcp` 默认采用**严格 Workspace 句柄机制**：

1. **严格模式（未传 `--cwd`，默认）**：
   - 使用相对路径（如 `src/main.go`）或省略 `path`/`cwd` 时，**必须传入 `workspace` ID**。
   - Agent 只需在任务开始时调用一次 `workspace(path="~/projects/my-app")`（或绝对路径）获取短 ID（如 `my-app`），后续在 `read`、`write`、`edit`、`bash`、`grep`、`find`、`ls` 中传入 `workspace: "my-app"` 即可使用相对路径。
   - **绝对路径与 `~/` 路径无需打开工作区即可直接传入**（例如单次读取 `~/.ssh/config`）。
   - 若执行 `bash`，`bash` 内的 `cd` 不会修改外部 workspace 绑定。
2. **持久化**：
   - 已打开的工作区映射会持久化保存至系统配置目录的 `mypc-mcp/workspaces.json`（Linux 通常为 `~/.config/mypc-mcp/workspaces.json`），服务重启后原有 ID 依然有效；可通过 `--workspace-file` 指定路径。
   - 调用 `workspace()`（无参）可查看当前保存的所有工作区；调用 `workspace(action="close", id="<id>")` 可移除。
3. **指定默认目录模式（可选 `--cwd`）**：
   - 若启动时传入 `--cwd /path/to/dir`，未传 `workspace` 的相对路径将默认基于该目录解析，同时仍可使用 `workspace` 工具隔离其他目录。

## CLI 参数

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `--cwd` | 空（严格模式） | 可选的默认工作目录；省略时相对路径必须指定 `workspace` |
| `--workspace-file` | `<UserConfigDir>/mypc-mcp/workspaces.json` | 工作区持久化文件路径 |
| `--tools` | `workspace,read,write,edit,bash,grep,find,ls` | 逗号分隔的启用工具列表 |
| `--shell` | `builtin` | Shell 后端：`builtin`（内置纯 Go Bash）或 `native`（系统原生 Shell） |
| `--http` | 空（`stdio` 模式） | 启用 Streamable HTTP 监听地址，如 `127.0.0.1:8080` |
| `--token` | 空 | `--http` 模式下的可选 Bearer 鉴权 Token |
| `--confirm-destructive` | `false` | 开启后将 `write` 与 `bash` 标为 `destructiveHint=true`，提示客户端弹窗确认 |
| `--version` | `false` | 打印版本号并退出 |

## 开发与发布

```bash
make dev                          # 本地 stdio 模式运行
make dev-http ADDR=127.0.0.1:8080 # 本地 HTTP 模式运行
make test                         # 运行 go test -race 与 go vet
make build                        # 交叉编译 6 平台二进制并组装 dist/npm
make bump                         # 递增 patch 版本（支持 TYPE=minor|major 或 VERSION=x.y.z）
make publish                      # 测试、提交、打 tag 并推送以触发 GitHub Actions OIDC 自动发布
```
