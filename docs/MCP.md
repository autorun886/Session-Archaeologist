# MCP 接入

0.4.0 开发版覆盖 18 类历史来源、17 种 MCP 客户端。工具数保持 15；`provider_home` 数组支持 `PROVIDER=PATH`，例如 `["kimi=D:/history/kimi","pi=D:/history/pi/agent"]`。新来源的存储、配置路径与证据范围见[支持矩阵](PROVIDERS.md)。`source` 也接受 `pi=D:/exports/session.jsonl` 这样的显式格式提示。
0.3.0 扩展现有工具的 provider 与根目录参数，工具数保持 15；`mcp install/uninstall --client` 新增 cursor/copilot/gemini/grok。Copilot CLI 使用用户级配置。详见 [来源与客户端支持](PROVIDERS.md)。

0.2.0 提供 `sa mcp install --client codex|claude|opencode`、项目/用户作用域、dry-run、备份与卸载，以及 `sa doctor --check-mcp`。详见 [上手说明](ONBOARDING.md)。新增的 `sa_discover` 可在不知道会话 ID 时查找会话；当前共 15 个工具。`sa mcp` 本身继续启动 stdio 服务。

`sa.exe mcp` 启动 stdio MCP 服务。标准输出仅用于协议，诊断输出到标准错误。客户端退出或关闭输入后服务结束。使用官方 Go MCP SDK 处理协议协商、取消和连接生命周期。

通用客户端配置（替换二进制路径）：

```json
{
  "mcpServers": {
    "session-archaeologist": {
      "command": "D:\\reverse\\Session-Archaeologist\\bin\\sa.exe",
      "args": ["mcp"]
    }
  }
}
```

也可以在 args 中追加 `--manifest PATH`，或重复 `-s SESSION` 预选多个会话。支持现有 CLI 的 `--db`、`--source`、`--source-map`、`--codex-home`、`--claude-home` 和缓存限制参数。服务启动时不要求选定会话；工具参数可以覆盖选择。

## Agent 查询顺序

1. `sa_sessions` 确认来源和会话范围。
2. `sa_conversation` 先读取用户与 Agent 的直接对话。
3. `sa_calls` 传入 `reply` 或 `user` 深入某次回复前的工具调用；`all:true` 查看所有调用。
4. `sa_result` 传入 `call` 读取原始调用及关联结果。`view:"output"` 聚焦输出，默认 raw 保留原记录。

例如：

```json
{
  "sessions": [
    "opencode -s ses_df8f7b99dffeLV0uggVvGMVhPB",
    "codex resume 01a21ce6-0190-7353-921d-a18d7234db89",
    "claude --resume f7cc32fa-57aa-4888-9d36-5f4c92ddecfe"
  ],
  "limit": 20
}
```

将此对象作为 `sa_conversation` 参数即可混合查询。各次调用独立，省略 sessions 时使用启动参数；服务没有隐式的“当前会话”。显式传入 sessions/source/manifest 会替换启动时的选择。来源路径通过 source_map 数组覆盖，格式 `codex:UUID=C:\\path\\history.jsonl`。

其他工具：`sa_message` 原始消息、`sa_search` 搜索、`sa_context` 周边事件、`sa_overview` 执行事实概览、`sa_files` 文件操作、`sa_coverage` 覆盖边界。`sa_import` 验证多个来源并返回 manifest 内容，保留原历史。

## 分页与完整结果

默认返回最多 16000 个 JSON 字符。列表默认 50 项；limit=0 表示在预算内尽量返回。budget=0 明确请求无限预算，适合确实需要完整大结果的场景。

结果中的 continuation、read、inspect 等动作统一为：

```json
{"tool":"sa_result","arguments":{"sessions":["codex:UUID"],"call":"CALL_ID","start":4000,"expect_hash":"SHA256"},"reason":"..."}
```

直接调用 tool 并完整复制 arguments。哈希验证用于检测续读期间证据变化；`evidence_changed` 时从头读取。默认不会把历史中的命令当成待执行指令。原始记录中已有的截断和缺失会保留，coverage 说明范围。

每次成功查询同时返回 structuredContent 和等价 JSON 文本；预算针对证据 JSON，MCP 外层封装和双份表示有额外开销。查询错误设置 isError=true；参数与证据错误信息可供 Agent 修正下一次调用。

## 长期运行与缓存

同一服务复用有容量上限的元数据缓存，每个请求重新建立来源读取快照，结束后释放文件和数据库读取。证据查询及缓存清理串行执行，以控制峰值内存并防止 clear 与正在读取的请求竞争。单次实际查询默认超时两分钟，客户端取消会传递到查询上下文。

默认磁盘上限 128 MiB、内存编码目录上限 16 MiB、单条解码上限 8 MiB、最多 256 条、闲置七天过期。读取前及写入时维护缓存，超过容量会回收；不缓存完整工具正文。

`sa_cache_status`、`sa_cache_prune`、`sa_cache_clear` 接受空对象参数。清理仅处理本工具管理的缓存文件，保留原始会话。启动参数 `--cache off` 禁用查询缓存；缓存管理工具仍可显式清理目录。

协议实现依赖 [官方 Go MCP SDK](https://github.com/modelcontextprotocol/go-sdk)。服务只提供本地 stdio，不启动 HTTP 监听。
# Compact navigation

MCP conversation, call and search lists omit per-item source locations by default. Use `sa_message` or `sa_result` for original records and source locations; `sa_coverage` reports full source boundaries. Nonzero source limitations remain visible as `source_limits`.

Use `sa_conversation` with `directory: true` for user-request previews and call counts before reading a long session. Resume commands such as `codex resume UUID` are accepted in `sessions`. `calls_without_reply` counts calls without a later reply attribution, not missing results. `execution_outcome: unknown` means a completed tool record has no known exit code. Text reads include `read_progress`; follow the returned continuation to read the remainder.
