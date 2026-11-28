# Session Archaeologist

**让 AI 查回它做过的事。**

中文 | [English](README.md) · [npm](https://www.npmjs.com/package/session-archaeologist)

上次那个问题是怎么解决的？运行过什么命令？哪次尝试失败了？上下文压缩后，关键工具输出还在哪里？

**Session Archaeologist 将 18 种编程 Agent 的本地历史变成可查询、可追溯的记录。** 覆盖 OpenCode、Codex、Claude Code、Cursor、Copilot CLI、Gemini CLI、Grok Build，以及 Kimi、Hermes、Pi、OpenClaw 等。你可以在终端查询，也可以通过 MCP 让 Agent 按需查阅。各格式的实际支持深度见[完整矩阵](docs/PROVIDERS.md)。

```text
用户与 Agent 的对话  →  某次回复前的工具调用  →  原始参数与结果
      先了解经过              再定位操作              最后核对证据
```

从几句对话开始，逐层找到真正需要的命令和结果。长会话也可以分段读取。

## 什么时候用它？

- **接着做之前的工作**：换了窗口、换了 Agent，或经历多轮上下文压缩后，查回先前的调查与实现过程。
- **找回有效做法**：定位曾经成功的命令、配置和修改步骤，核对当时实际返回的结果。
- **复盘失败尝试**：搜索报错，查看前后事件，了解试过哪些方法、哪里出了问题。
- **跨会话整理经验**：同时读取多个 Agent 的会话，为工作总结、交接说明和后续决策提供原始依据。

例如，接入 MCP 后，你可以让 Agent：

> 帮我回顾这个 Codex 会话。先看用户和助手的对话，找到最终方案，再按需查看之前的工具调用。列出关键命令、失败尝试和验证结果，并附上来源。

工具负责取回记录，Agent 负责理解和总结；查询工具本身无需模型 API。

## 它有什么优势？

| 特点 | 对你有什么用 |
| --- | --- |
| **先对话，再深入** | 先理解需求与结论，感兴趣时再看工具细节，减少无关日志进入上下文。 |
| **回到原始证据** | 查看实际参数、输出、错误和退出码，核对当时到底发生了什么。 |
| **18 种来源一起查** | Cursor 桌面记录与多种编码 CLI 历史可混合选择，方便复盘分散在不同 Agent 中的工作。 |
| **适合 Agent 使用** | 15 个 MCP 工具，带来源定位与后续读取动作，方便持续追查。 |
| **本地读取，保留历史** | 无需上传历史或部署额外服务；工具直接读取原始数据库或 JSONL。 |
| **按需加载，有界缓存** | 完整正文需要时才读，元数据缓存支持容量回收、过期及手动清理。 |
| **安装即可运行** | npm 包内附带六个平台版本，无需安装 Go 或对应的 Agent CLI。 |

## 安装：一条命令

需要 **Node.js 20 或更新版本**，支持 **Windows、Linux、macOS 的 x64 / arm64**。

```sh
npm install -g session-archaeologist
sa --help
```

`sa` 和 `session-archaeologist` 是同一个工具的两个命令名称。安装时直接使用包内的预编译程序，无需额外下载原生二进制。

**0.4.0 开发版：** 已覆盖 CC Switch 的 17 类会话来源，加上 Cursor 共 18 类；支持 17 种客户端的 MCP 注册。部分格式仅保存展示对话，具体证据范围见[支持矩阵](docs/PROVIDERS.md)。新适配需使用 0.4.0 构建：`npm install -g ./dist/session-archaeologist-0.4.0.tgz`。从 npm 仓库安装会取得已发布版本，请用 `sa --version` 核对。

安装后，用命令显式注册到目标 MCP 客户端：

```sh
sa --version
sa doctor --check-mcp
sa mcp install --client codex
```

`--client` 支持[客户端矩阵](docs/PROVIDERS.md#mcp-client-configuration)中的 17 种来源，包括 `claude`、`cursor`、`copilot`、`kimi`、`hermes`、`pi` 和 `omp`。OpenClaw 支持历史读取，其参考集成没有原生 MCP 配置。默认安装到用户作用域；项目级使用 `--scope project --project PATH`，Copilot CLI 使用用户级配置。`--dry-run` 可预览修改，`sa mcp uninstall --client codex` 可卸载注册。修改前会备份已有配置，完成后重新加载客户端 MCP 连接。

配置位置、格式与诊断行为详见 [0.2.0 上手说明](docs/ONBOARDING.md)。单独执行 npm 安装保持客户端配置原样。

新增来源示例：

```sh
sa discover --provider cursor --recent 20
sa conversation "copilot --resume SESSION_ID"
sa conversation "gemini --resume SESSION_ID"
sa conversation "grok --resume SESSION_ID"
sa mcp install --client cursor
```

[来源支持矩阵与格式说明](docs/PROVIDERS.md)列出了路径、原文定位与兼容范围。Copilot 当前接入 CLI；Gemini、Grok 的 JSONL 以物理历史视图保留 patch/rewind 边界；Cursor TXT 中的工具注释按原始文本保留。

## 先用一次：查看一个旧会话

不记得 session ID？先查最近会话：

```sh
sa sessions --recent 20
sa discover --provider codex --project PATH --recent 20
sa discover --query "regression"
```

发现结果包含项目路径、短标题预览及可直接使用的读取动作，MCP 对应 `sa_discover`。标题查询基于有限预览；选定会话后，可用 `search` 搜索完整记录。

### 1. 把恢复会话的命令交给它

将你已有的恢复命令放在引号中，作为查询参数：

```sh
sa conversation "codex resume UUID"
sa conversation "claude --resume UUID"
sa conversation "opencode -s ses_SESSION_ID"
```

把 `UUID`、`ses_SESSION_ID` 替换成真实会话 ID。恢复命令在这里用于定位历史，工具直接读取对应记录。

默认先展示用户与 Agent 的直接对话及压缩标记，工具输出留待下一步查看。结果为 JSON，适合脚本和 Agent 使用。

### 2. 找到感兴趣的回复，查看之前的调用

从对话中复制回复条目的 `id`，再从调用列表中复制调用的 `id`：

```sh
sa calls -s codex:UUID --reply REPLY_ID
sa result -s codex:UUID --call CALL_ID --view output
```

这样就能从“Agent 最后说了什么”，追到“它做过哪些操作、工具返回了什么”。如果想查看整个用户请求期间的调用，使用 `--user USER_MESSAGE_ID`；`--all` 可查看全部调用。

### 3. 直接搜索，或先看执行概览

```sh
sa search -s codex:UUID --in output --query "error"
sa overview -s codex:UUID
sa context -s codex:UUID --at CALL_ID --before 3 --after 3
```

`overview` 展示各轮请求的执行概况；`context` 帮你查看某次调用或消息前后的事件。

## 多个会话，一起查

同一次查询可以混合多个来源。下面三条恢复命令会被选入同一查询：

```sh
sa conversation "opencode -s ses_SESSION_ID" "codex resume UUID" "claude --resume UUID"
```

经常使用同一组会话，可以保存为清单：

```sh
sa import "codex resume UUID" "claude --resume UUID" --out sessions.json
sa conversation --manifest sessions.json
sa search --manifest sessions.json --in output --query "error"
```

清单保存会话和来源路径的引用，原始历史继续留在原处。也支持用 `--source PATH` 直接选择 Codex / Claude Code 的 JSONL 文件。

## 让 Agent 自己查：接入 MCP

完成 npm 全局安装后，在客户端的 MCP 配置入口添加一个 **stdio** 服务。以下为采用 `mcpServers` JSON 结构的客户端示例；具体配置文件和格式由客户端决定。

**Windows：**

```json
{
  "mcpServers": {
    "session-archaeologist": {
      "command": "cmd",
      "args": ["/c", "sa", "mcp"]
    }
  }
}
```

**Linux / macOS：**

```json
{
  "mcpServers": {
    "session-archaeologist": {
      "command": "sa",
      "args": ["mcp"]
    }
  }
}
```

客户端进程的 PATH 需要包含 Node 和全局 npm 命令。若使用独立二进制，则直接配置程序的绝对路径，args 为 `["mcp"]`。

重新加载客户端的 MCP 服务后，让 Agent 调用 `sa_sessions` 或 `sa_conversation`，并传入你要调查的会话。例如，`sa_conversation` 的参数：

```json
{
  "sessions": ["codex resume UUID", "claude --resume UUID"],
  "limit": 20
}
```

Agent 可以按 `sa_conversation` → `sa_calls` → `sa_result` 逐层读取，也可以使用搜索、事件上下文和覆盖报告。结果中会提供下一步可调用的 `tool` 与 `arguments`。

想固定调查范围，可将启动参数改为 `mcp --manifest PATH`。完整说明见 [MCP 文档](docs/MCP.md)，另提供 [Windows npm 配置](examples/mcp-config.npm.windows.json)、[Linux/macOS npm 配置](examples/mcp-config.npm.json) 和 [独立二进制配置](examples/mcp-config.json)。

## 长记录、原文与缓存

默认每次返回最多 **16000 个 JSON 字符**、列表最多 **50 项**。更多内容通过结果中的续读动作获取，续读时使用哈希校验检测证据是否变化。确实需要一次完整返回时：

```sh
sa result -s codex:UUID --call CALL_ID --view raw --budget 0
```

完整读取仍以原始历史实际保存的内容为准。源记录中已有的截断、缺失和压缩边界会保留或在 `coverage` 中说明。Claude Code 子 Agent sidecar 当前列入覆盖清单，尚待自动展开。

缓存只保存精简元数据目录。默认磁盘上限 **128 MiB**、内存编码目录上限 **16 MiB**，最多 **256 条**、闲置 **7 天**过期；解析与查询结果另有临时内存开销。

```sh
sa cache status
sa cache prune
sa cache clear
```

清理仅处理本工具管理的缓存文件。`--cache off` 可禁用查询缓存，`--profile` 可查看加载诊断。

## 按需求查命令

| 我想…… | CLI 命令 | MCP 工具 |
| --- | --- | --- |
| 不知道 ID，先找会话 | `discover` | `sa_discover` |
| 确认选中了哪些会话 | `sessions` | `sa_sessions` |
| 看用户与 Agent 的对话 | `conversation` | `sa_conversation` |
| 看回复背后的操作 | `calls` | `sa_calls` |
| 核对工具的原始结果 | `result` | `sa_result` |
| 读取原始消息 | `message` | `sa_message` |
| 搜索命令、报错或输出 | `search` | `sa_search` |
| 快速了解一轮工作 | `overview` | `sa_overview` |
| 看某条事件的前后经过 | `context` | `sa_context` |
| 检查记录范围和缺失来源 | `coverage` | `sa_coverage` |
| 查看结构化文件操作 | `files` | `sa_files` |
| 复用一组会话 | `import` | `sa_import` |
| 检查或清理缓存 | `cache status/prune/clear` | `sa_cache_status/prune/clear` |

## 文档与开发

- [来源支持矩阵、存储格式与新客户端接入](docs/PROVIDERS.md)
- [0.2.0 上手、MCP 注册与环境诊断](docs/ONBOARDING.md)
- [CLI 详细参数、来源位置和兼容范围](docs/CLI.md)
- [MCP 接入与调用约定](docs/MCP.md)
- [代码目录、构建与开发说明](docs/DEVELOPMENT.md)

源码构建需要 **Go 1.25+**；以 Windows PowerShell 为例：

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -o bin/sa.exe ./cmd/sa
go test ./...
go vet ./...
```

独立二进制运行时无需 Node。维护者可用 `npm run build`、`npm test` 和 `npm pack --pack-destination dist` 构建并验证 npm 包。
