# 0.2.0：安装、找会话与诊断

本页保留 0.2.0 的原有客户端说明。0.3.0 的 Cursor、Copilot CLI、Gemini CLI、Grok Build 接入及格式边界见 [来源支持矩阵](PROVIDERS.md)。

本页对应当前源码及本地构建的 0.2.0。发布到 npm 前，registry 上的 0.1.0 保持原有功能。先用 `sa --version` 确认实际运行版本；源码直接构建时显示 `dev`，npm 发布构建会注入 package.json 中的版本。

## 一键注册 MCP

```sh
sa mcp install --client codex
sa mcp install --client claude
sa mcp install --client opencode
```

默认修改用户级配置。项目级配置可使用：

```sh
sa mcp install --client codex --scope project --project PATH
sa mcp install --client claude --scope project --project PATH
sa mcp install --client opencode --scope project --project PATH
```

| 客户端 | 用户级位置 | 项目级位置 |
| --- | --- | --- |
| Codex | `CODEX_HOME/config.toml`，默认 `~/.codex/config.toml` | `.codex/config.toml` |
| Claude Code | `~/.claude.json`；设置 `CLAUDE_CONFIG_DIR` 时使用该目录内 `.claude.json` | `.mcp.json` |
| OpenCode | `XDG_CONFIG_HOME/opencode/opencode.jsonc`，默认 `~/.config/opencode/`；优先已有 jsonc/json 文件 | `opencode.jsonc` 或已有 `opencode.json` |

`--config PATH` 可显式指定目标文件。安装程序直接注册当前运行的原生二进制绝对路径；通过 npm 安装时就是包内对应平台的二进制。升级或移动安装位置后，可重复执行 install 刷新路径。

```sh
sa mcp install --client codex --dry-run
sa mcp uninstall --client codex
```

dry-run 返回目标、启动命令和是否变化，保持配置及目录原样。实际修改前生成 `.sa-backup-时间戳` 备份，只增加或移除本工具的服务项。重复安装相同内容或重复卸载会返回 `changed:false`。已有配置语法错误时先修复语法。备份可能包含原配置中的凭据，文件按私有权限创建。

JSONC 编辑保留其他字段和注释；TOML 编辑保留其他表与文本。本工具已有注册项中的额外参数如 env 会保留。内联或根部 dotted TOML 服务配置需要先转换成标准 `[mcp_servers.session-archaeologist]` 表。

OpenCode 的 `--opencode-format auto` 保留已有 MCP 形状；新配置默认使用当前官方 `mcp.servers` 结构。旧版本可显式使用 `--opencode-format v1`，生成 `mcp.<name>` 与 `enabled:true`；`v2` 使用 `mcp.servers.<name>`。若手动切换格式，先按原格式卸载，再按新格式安装。

配置完成后，重新加载客户端的 MCP 连接。客户端自身的项目可信与 MCP 审批规则仍适用；注册配置和客户端已加载该配置是两个独立状态。

## 不记得 session ID？先找

```sh
sa sessions --recent 20
sa discover --provider codex --project PATH --recent 20
sa discover --query "regression"
```

`sessions` 不传 ID 时进入发现模式；传入 ID 时保留原有详情查询。`discover` 明确执行发现。结果按修改时间倒序排列，包含 provider、session_id、项目路径、短标题及可执行的 read 动作。

`--project` 匹配指定目录及其子目录。`--query` 对标题预览和 ID 做大小写不敏感匹配；原生 JSONL 的预览最多来自开头 64 KiB，这不是完整历史全文检索。需要全文时，在选定会话后使用 `search`。

每个 read 动作携带选定的原始来源路径，可以直接用于后续 conversation 查询。来源缺失或格式异常以 warnings 说明；空列表也可能表示筛选条件没有匹配项。子 Agent sidecar 不混入顶层会话列表。

MCP 对应工具为 `sa_discover`；`sa_sessions` 在没有任何显式或启动时默认选择时也会发现会话：

```json
{"provider":"codex","project":"D:/project","recent":20}
```

## 检查环境

```sh
sa --version
sa doctor
sa doctor --check-mcp
sa doctor --client codex --scope project --project PATH
```

doctor 检查来源位置与权限、OpenCode 所需表结构、缓存状态及所选作用域的 MCP 配置语法和注册状态。缺少未使用的来源属于正常情况。`--check-mcp` 额外启动当前二进制，执行真实 stdio 握手、工具列表查询和连接关闭；它不代表目标客户端已加载或批准该服务。

诊断为 JSON，包含 `ok`、`readable_sources` 和逐项 `checks`；脚本可以读取 `ok` 判断环境状态。诊断过程成功执行时退出码为 0，具体环境问题反映在 `ok:false` 及 checks 中。诊断输出不打印历史正文或完整客户端配置。

## 配置格式依据

- [Codex MCP 配置](https://developers.openai.com/codex/mcp)
- [Claude Code MCP 作用域](https://code.claude.com/docs/en/mcp)
- [OpenCode MCP 配置](https://opencode.ai/docs/mcp-servers/)
- [OpenCode 配置位置](https://opencode.ai/docs/config/)
