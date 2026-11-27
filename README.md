# Session Archaeologist

**从对话回到执行证据。**

中文 | [English](README.en.md)

Session Archaeologist 是面向用户与 AI Agent 的本地会话历史查询工具。它读取 **OpenCode、Codex 和 Claude Code** 的原始记录，帮助你找回上下文压缩前仍保存在历史中的命令、工具参数、执行结果和决策背景。

先看用户与 Agent 的直接对话，再按需深入某次回复前的工具调用，最后读取单次调用的原始结果。CLI 与 stdio MCP 共用查询核心，Windows 下以单个 Go 二进制运行。

## 功能

- **多来源、多会话**：一次选择多个会话，支持混合三种 Agent 的历史。
- **逐层取证**：直接对话 → 回复或用户请求关联的调用 → 原始输入与结果。
- **搜索与定位**：关键词、正则、工具名、路径和状态过滤，以及事件上下文。
- **执行概览**：每轮请求的工具分布、记录中的错误、退出码及结构化文件操作。
- **来源追溯**：保留会话 ID、原始消息及数据库或 JSONL 来源位置。
- **大结果续读**：字符预算、分页和哈希校验续读，按需获取完整原文。
- **MCP 接入**：14 个工具，返回可直接继续调用的 MCP 动作。
- **有界缓存**：精简元数据目录、按需读取正文、容量回收及过期清理。

工具保留原始历史，无需额外数据库、索引服务或模型 API。历史中的命令只作为证据读取。

## 构建

需要 **Go 1.25 或更新版本**。首次构建需要下载依赖。

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -o bin/sa.exe ./cmd/sa
```

构建后运行仅需 `sa.exe`，无需安装 Go、Node、Python 或对应 Agent CLI。

## 快速开始

将示例中的 `SESSION_ID`、`UUID` 和路径替换为实际值。可直接传入熟悉的恢复命令，也可使用 `-s` 选择会话：

```powershell
.\bin\sa.exe sessions "opencode -s ses_SESSION_ID" "codex resume UUID" "claude --resume UUID"
.\bin\sa.exe conversation "opencode -s ses_SESSION_ID" "codex resume UUID" "claude --resume UUID" --limit 20
.\bin\sa.exe conversation -s codex:UUID -s claude:UUID
```

会话按选择顺序展示，重复选择会去重。每项保留所属会话，跨会话关系由使用者依据证据判断。

从对话结果复制回复条目的 `id`，或用户请求的消息 ID，深入工具调用：

```powershell
.\bin\sa.exe calls -s codex:UUID --reply REPLY_ID
.\bin\sa.exe calls -s codex:UUID --user USER_MESSAGE_ID
.\bin\sa.exe result -s codex:UUID --call CALL_ID --view output
.\bin\sa.exe result -s codex:UUID --call CALL_ID --view raw --budget 0
```

`--user` 覆盖整轮请求，包括尚无回复的调用；`calls --all` 查看全部调用。默认调用列表只展示输入预览；`result` 默认读取原始记录，`--view input` 或 `output` 聚焦具体字段。

```powershell
.\bin\sa.exe search -s codex:UUID --in output --query 'error'
.\bin\sa.exe overview -s codex:UUID
.\bin\sa.exe context -s codex:UUID --at CALL_ID --before 3 --after 3
.\bin\sa.exe coverage -s codex:UUID
```

## 导入并复用多个会话

`import` 解析并校验来源，保存包含会话 ID 和来源路径的 JSON 清单：

```powershell
.\bin\sa.exe import "opencode -s ses_SESSION_ID" "codex resume UUID" "claude --resume UUID" --out sessions.json
.\bin\sa.exe conversation --manifest sessions.json
.\bin\sa.exe search --manifest sessions.json --in output --query 'error'
```

也可直接选择原生 JSONL 文件：

```powershell
.\bin\sa.exe import --source 'D:\histories\codex.jsonl' --source 'D:\histories\claude.jsonl' --out sessions.json
```

清单保存引用，原始历史继续留在原处。`--manifest` 和 `--source` 均可重复传入。

## 接入 MCP

在支持 stdio MCP 的客户端中添加配置，将二进制路径替换为实际路径：

```json
{
  "mcpServers": {
    "session-archaeologist": {
      "command": "D:\\tools\\sa.exe",
      "args": ["mcp"]
    }
  }
}
```

如需预选会话，将 args 设为 `["mcp", "--manifest", "D:\\histories\\sessions.json"]`。Agent 也可在工具参数的 `sessions` 数组中传入多个完整恢复命令或会话标识。

推荐调用顺序：`sa_sessions` → `sa_conversation` → `sa_calls` → `sa_result`。续读动作包含 `tool` 与 `arguments`，可直接继续调用。每次调用使用显式选择或服务启动时的默认选择。

详见 [MCP 接入说明](docs/MCP.md) 和 [客户端配置模板](examples/mcp-config.json)。

## 命令与工具

| CLI | MCP | 用途 |
| --- | --- | --- |
| `sessions` | `sa_sessions` | 会话信息、记录数量与未归属调用 |
| `conversation` | `sa_conversation` | 直接对话及压缩标记 |
| `calls` | `sa_calls` | 按回复、用户请求或全部范围查看调用 |
| `result` | `sa_result` | 原始工具调用及关联结果 |
| `message` | `sa_message` | 原始消息记录 |
| `search` | `sa_search` | 消息与工具输入、输出搜索 |
| `overview` | `sa_overview` | 每轮请求的执行事实概览 |
| `context` | `sa_context` | 锚点前后的事件 |
| `coverage` | `sa_coverage` | 来源边界、压缩及相关资源 |
| `files` | `sa_files` | 结构化记录中的文件操作 |
| `import` | `sa_import` | 校验来源并返回清单；CLI 支持 `--out` 保存 |
| `cache status/prune/clear` | `sa_cache_status/prune/clear` | 缓存检查、回收与清空 |

## 来源与覆盖范围

| 来源 | 默认位置 | 覆盖参数 |
| --- | --- | --- |
| OpenCode | `%USERPROFILE%\.local\share\opencode\opencode.db`，支持 `XDG_DATA_HOME` | `--db PATH` |
| Codex | `CODEX_HOME` 或 `%USERPROFILE%\.codex` 下的 `sessions`、`archived_sessions` | `--codex-home PATH` |
| Claude Code | `CLAUDE_CONFIG_DIR` 或 `%USERPROFILE%\.claude` 下的 `projects` | `--claude-home PATH` |

OpenCode 当前支持 `session_v2`、`session_message` 和 `session_part` 格式；Codex 与 Claude Code 读取原生 JSONL。通过 `--source` 指定文件，或通过 `--source-map provider:UUID=PATH` 覆盖已选来源的路径。

结果以原始记录保留的证据为准：已有截断、缺失和压缩边界会保留或在覆盖报告中说明。Claude Code 子 Agent sidecar 当前列入覆盖清单，尚待自动展开。文件操作提取基于结构化工具参数；任意 shell 脚本的实际文件变更仍需核对结果。

## 输出与缓存

数据输出为 JSON，当前 `schema_version` 为 `0.2`。默认每次最多返回 **16000 个 JSON 字符**、列表最多 **50 项**。`--budget 0` 请求无限预算，`--limit 0` 在预算内尽量返回全部条目。后续内容使用返回的续读动作读取；哈希变化时重新开始读取。

缓存保存精简元数据目录，完整工具正文按需从来源读取。默认限制：磁盘 **128 MiB**、内存编码目录 **16 MiB**、单条解码 **8 MiB**、最多 **256 条**、闲置 **7 天**过期。这些是缓存上限，查询和解析仍有临时内存开销。

```powershell
.\bin\sa.exe cache status
.\bin\sa.exe cache prune
.\bin\sa.exe cache clear
.\bin\sa.exe conversation -s codex:UUID --cache off --profile
```

清理仅处理本工具管理的缓存文件。MCP 长期运行时复用有界缓存，并串行执行查询与清理以控制峰值内存。

## 文档与验证

- [代码目录与开发说明](docs/DEVELOPMENT.md)
- [CLI 参数、用法与当前边界](docs/CLI.md)
- [MCP 接入与调用约定](docs/MCP.md)
- [MCP 客户端配置模板](examples/mcp-config.json)

```powershell
go test ./...
go vet ./...
```
