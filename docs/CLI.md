# CLI 使用说明（输出协议 0.2）

0.4.0 开发版支持 18 类来源；新增 `--provider-home PROVIDER=PATH`（可重复）和 `--source PROVIDER=PATH` 格式提示。客户端注册支持 17 种客户端；DSH 默认处理 web、desktop 和已初始化的 headless/acp profile。详见[来源与 MCP 配置矩阵](PROVIDERS.md)。
0.3.0 新增 Cursor、GitHub Copilot CLI、Gemini CLI 和 Grok Build，继续复用全部查询命令。根目录覆盖、来源选择、原始记录定位及兼容边界见 [来源支持矩阵](PROVIDERS.md)。

0.2.0 新增 `--version`、`doctor [--check-mcp]`、`discover`、不带 ID 的 `sessions` 发现，以及 `mcp install/uninstall --client codex|claude|opencode`。使用与配置位置见 [上手说明](ONBOARDING.md)。版本号和输出 schema 独立：二进制版本为发布版本或 `dev`，输出 schema 仍为 `0.2`。

Windows / Go / 单二进制，读取本机 OpenCode、Codex 和 Claude Code 原始历史。OpenCode 支持 `session_v2`、`session_message` 以及 `session_part` 中的 assistant parts；旧版 `session` / `message` / `part` 格式尚未支持。Codex 和 Claude Code 读取原生 JSONL 文件，无需安装或启动对应 CLI。通过 `sa mcp` 启动 stdio MCP，详见 [MCP 接入](MCP.md)。

推荐调查顺序：`conversation` 找请求和回复 → `overview` 看执行概览 → `search` 定位证据 → 按返回的 `read` / `context` 参数深入 → `coverage` 核对尚未展开的来源。所有数据响应带 `schema_version: "0.2"`、字符预算和必要的续读参数。

## 构建

需要 Go 1.25 或更新版本；首次构建需要下载依赖。

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -o bin/sa.exe ./cmd/sa
go test ./...
```

运行时仅需 `sa.exe`，无需安装 Go、Node、Python 或 OpenCode CLI。

## 多会话输入

这些来源可以在一次命令中混合选择，既接受带引号的完整命令，也接受展开的命令参数；这些内容仅用于选择历史，不会执行 resume 命令。

```powershell
.\bin\sa.exe sessions "opencode -s ses_df8f7b99dffeLV0uggVvGMVhPB" "codex resume 01a21ce6-0190-7353-921d-a18d7234db89" "claude --resume f7cc32fa-57aa-4888-9d36-5f4c92ddecfe"
.\bin\sa.exe conversation codex resume 01a21ce6-0190-7353-921d-a18d7234db89 claude --resume f7cc32fa-57aa-4888-9d36-5f4c92ddecfe
.\bin\sa.exe conversation -s codex:01a21ce6-0190-7353-921d-a18d7234db89 -s claude:f7cc32fa-57aa-4888-9d36-5f4c92ddecfe
```

OpenCode 的规范 session ID 保持 `ses_...`；另外两种来源使用 `codex:UUID`、`claude:UUID`，避免跨来源 UUID 冲突。也接受裸 UUID，但它必须在本机查找中只命中一个来源。重复选择去重并保留输入顺序；结果不合并成推断的跨会话时间线。

### 保存和重用会话清单

```powershell
.\bin\sa.exe import "codex resume 01a21ce6-0190-7353-921d-a18d7234db89" "claude --resume f7cc32fa-57aa-4888-9d36-5f4c92ddecfe" --out sessions.json
.\bin\sa.exe conversation --manifest sessions.json
.\bin\sa.exe overview --manifest sessions.json
.\bin\sa.exe search --manifest sessions.json --in output --query '报错关键词'
```

`import` 解析并校验来源；`--out` 保存完整 JSON 清单，不传则输出解析结果。清单记录 provider、session ID 和原始 JSONL 路径；有 OpenCode 时还保存原始数据库路径。它不复制、搬移或改写会话正文，也不生成新的历史数据库。输出要求 `.json`，并防止覆盖所选原始记录。

`--manifest` 可重复传入，清单路径中的相对源文件路径按清单所在目录解析；也可与其他 session 选择合并。所有查询命令均可复用清单。来源移动后可重新导入，或使用 `--source-map provider:UUID=PATH` 覆盖已选来源路径。

### 直接选择 JSONL 文件和自定义根目录

```powershell
.\bin\sa.exe import --source 'D:\histories\codex.jsonl' --source 'D:\histories\claude.jsonl' --out selected.json
.\bin\sa.exe conversation --source 'D:\histories\codex.jsonl' --source 'D:\histories\claude.jsonl'
.\bin\sa.exe sessions "codex resume UUID" --codex-home 'D:\codex-data'
.\bin\sa.exe sessions "claude --resume UUID" --claude-home 'D:\claude-data'
```

- Codex 默认根目录为 `CODEX_HOME`，未设置时使用 `%USERPROFILE%\.codex`，查找 `sessions` 和 `archived_sessions` 下对应的 rollout JSONL。
- Claude Code 默认根目录为 `CLAUDE_CONFIG_DIR`，未设置时使用 `%USERPROFILE%\.claude`，查找 `projects` 下对应的 session JSONL。
- `--source` 可重复传入，依据原始元数据识别来源和 session ID；同一 provider/ID 对应多个不同文件时报告冲突。
- `--source-map codex:UUID=PATH` 或 `--source-map claude:UUID=PATH` 只覆盖已选来源，不额外选择会话；其优先级高于清单中的路径。
- 一次查询使用一个 OpenCode 数据库；只选择 Codex/Claude 时不打开 OpenCode 数据库。

### 原生记录的关联与证据

Codex 通过 `call_id` 关联 `function_call` / `custom_tool_call` 和对应输出；Claude Code 通过 `tool_use_id` 关联 `tool_use` 与 `tool_result`。工具结果容器中的 user 记录不作为新的用户请求。Claude 的调用归属会核对 `parentUuid` 祖先链，缺失父记录会出现在覆盖报告中；不将不同分支的调用强行归给同一回复。

`result` 的默认 raw 视图对这两种来源返回 `format: "linked_original_records"` 包装：`call`、`results` 保留完整原生 JSONL 记录，另带调用和结果的来源定位。`--view input` / `output` 提供聚焦视图。Codex 的 JSON 字符串 arguments 会解码为结构化 input；字面原始 arguments 仍保留在 raw 中。

JSONL 的 `source` 包含 provider、文件、物理行号、字节范围和 JSON Pointer。消息优先使用原生 UUID/ID；没有 ID 的事件使用行号 ID。可继续用 `message --message ID` 读取单条原始记录。所有消息都按物理记录顺序展示，分支关系以原始父链和覆盖提示保留。

首轮读取建立精简行索引，后续复用有容量限制的目录缓存，按字节位置读取需要的行。支持超过 64 KiB 的行、UTF-8 BOM、CRLF 和正常的尾部追加。尚未写完的末行在覆盖报告中标记，不当作完整证据；中间损坏的行会明确报告位置。截断、替换或同长度改写期间的查询会提示重试。索引缓存不包含完整调用正文或结果。

压缩记录保留为 compaction 标记，摘要可从原始消息读取；不把摘要当作已缺失的原文。Claude 子代理 sidecar 文件只列入覆盖清单，尚未自动展开。编排工具（例如 `exec`）以历史中实际记录的外层调用为单位，不执行或推断脚本中的嵌套调用。

以下是原有的 OpenCode 简写形式：

下列三种形式等价。传入的 `opencode` 字符串只用于提取 session ID，程序不会启动 OpenCode。

```powershell
.\bin\sa.exe sessions -s ses_df8f7b99dffeLV0uggVvGMVhPB -s ses_de5452448ffeBYcD9bjiuq65yE
.\bin\sa.exe sessions opencode -s ses_df8f7b99dffeLV0uggVvGMVhPB opencode -s ses_de5452448ffeBYcD9bjiuq65yE
.\bin\sa.exe sessions "opencode -s ses_df8f7b99dffeLV0uggVvGMVhPB" "opencode -s ses_de5452448ffeBYcD9bjiuq65yE"
```

重复 session ID 自动去重，保持输入顺序。每个结果都包含 session ID；多会话的列表按输入会话顺序连接，各会话内部按原始 `seq` 排列，不推断跨会话因果关系。

默认数据库路径为 `%USERPROFILE%\.local\share\opencode\opencode.db`；设置 `XDG_DATA_HOME` 时使用其下的 `opencode/opencode.db`。使用 `--db PATH` 可指定其他数据库。数据库以 `mode=ro` 和 `query_only` 打开，并在同一个读事务中读取多个会话，保留对 WAL 中已提交记录的可见性。

## 执行概览与事件上下文

```powershell
.\bin\sa.exe overview -s SESSION_ID
.\bin\sa.exe overview -s SESSION_ID --user USER_MESSAGE_ID
.\bin\sa.exe overview -s SESSION_ID --reply REPLY_ID
.\bin\sa.exe files -s SESSION_ID --user USER_MESSAGE_ID
.\bin\sa.exe calls -s SESSION_ID --user USER_MESSAGE_ID --failed
```

`overview` 默认每个用户请求一项，分别统计工具分布、工具错误、非零退出、源结果截断、未归属调用和压缩事件，并保留最多 5 个值得查看的调用和 5 个文件操作样例。`inspect_failures`、`inspect_files` 提供完整列表的可执行参数。`files` 的范围是结构化工具参数：read/write/edit 的明确路径，以及 apply_patch 的 Add/Update/Delete File 指令；不推断任意 shell 命令实际改动了哪些文件。

`--failed` 按记录的工具错误或非零退出过滤。它不表示识别了所有实验失败：脚本可能以 0 退出，但输出显示目标进程重启。工具不生成成功/失败结论。

```powershell
.\bin\sa.exe context -s SESSION_ID --at CALL_ID --before 5 --after 5
.\bin\sa.exe context -s SESSION_ID --at MESSAGE_ID --before 2 --after 2
```

`context` 按原始消息 seq 和 part 顺序返回事件预览。精确 event ID / 原始调用 ID 锚定单个事件；message ID 锚定该消息全部 parts。`window` 给出锚点、在该会话完整时间线中的起止位置和事件总数。分页的 `offset` 则相对这个窗口。窗口可以跨压缩节点，但始终属于一个会话；多会话同 ID 命中时需要缩小选择。

reasoning 仅显示记录存在的标记，长文本和工具参数只显示预览；原始消息仍由 `message` 读取。`before/after` 的计量单位是事件，包括内部事件标记，不是仅工具调用。

## 逐层查看

### 1. 直接对话

```powershell
.\bin\sa.exe conversation -s ses_df8f7b99dffeLV0uggVvGMVhPB -s ses_de5452448ffeBYcD9bjiuq65yE --limit 20
```

返回用户文本、assistant 对外文本和压缩标记，不展示 reasoning、工具结果、内部 synthetic 消息。每条 assistant 文本有独立 `id`、`message_id`、`call_count` 和 `source`。默认不展开调用 ID 数组；使用 `--call-ids` 可以恢复 `call_ids`。

用户条目提供 `turn_call_count` 和 `unanswered_call_count`：即使该请求被下一条用户消息打断、没有直接回复，也能发现期间发生的执行。assistant 条目中的 `call_count` 只计入它前面的调用区间；用户条目中的 `call_count` 为 0，应使用 `turn_call_count` 查看整轮数量。

压缩标记保留 `status`。读取其原始记录可查看压缩摘要和错误；此前的原始消息仍从历史表查询，不通过摘要重建。

### 2. 回复前的调用

从对话输出复制 assistant 条目的 `id`：

```powershell
.\bin\sa.exe calls -s SESSION_ID --reply 'MESSAGE_ID@PART_INDEX'
```

返回工具名、输入预览、状态和来源定位，不附带结果正文。预览优先选择 command/path 等字段，最多 240 个 Unicode 字符；`input_included` 表示完整参数是否包含在列表中，`preview_truncated` 只表示预览文本是否被截断，`input_characters` 是原始输入 JSON 的字符数。使用 `--full-input` 获取完整列表参数，也可通过 `result --view input` 单独读取一次调用的完整参数。同一条 assistant 消息可能依次包含“文本 → 调用 → 文本”，因此以 part 顺序界定区间：某条文本关联上一个对话文本之后、当前文本之前发生的工具调用。

原记录存在时还会显示 `exit_code` 和 `result_truncated`。`status=completed` 仅表示工具调用完成；退出码 0 也不代表实验目标达成，应继续核对结果正文。`--status STATUS` 按工具记录状态过滤。

工具后面若没有出现直接回复，调用保持未归属状态；新用户请求开始时关闭前一个执行区间，避免调用跨请求串线。`sessions` 返回 `unassigned_calls` 数量，以下命令可以查看全部调用，包括未归属项：

```powershell
.\bin\sa.exe calls -s SESSION_ID --all --tool bash --limit 20
```

按用户消息 ID 查询这一轮的全部调用，包括被后续消息打断、没有直接回复的调用：

```powershell
.\bin\sa.exe calls -s SESSION_ID --user USER_MESSAGE_ID
.\bin\sa.exe calls -s SESSION_ID --user USER_MESSAGE_ID --full-input
```

`--reply` 也接受原始 message ID，但若该消息包含多条直接文本，会提示使用精确条目 ID。

### 3. 原始结果

```powershell
.\bin\sa.exe result -s SESSION_ID --call 'MESSAGE_ID@PART_INDEX'
```

`raw` 视图读取完整工具 part，包含原始输入、输出、错误、状态、metadata 和子代理相关字段；响应受字符预算限制，需要时分段。也接受原始工具调用 ID。选择器在多个会话中命中多条记录时会报告歧义，应缩小到单个 session。

当参数包含很长的脚本、补丁或文件正文时，单独查看结果可避免重复读取输入：

```powershell
.\bin\sa.exe result -s SESSION_ID --call CALL_ID --view output
.\bin\sa.exe result -s SESSION_ID --call CALL_ID --view input
```

`--view output` 返回解码后的 `text`、原始 metadata 和工具状态；保留各文本块、`state.output` 和 `state.error`，不混入参数或 JSON 字段名。`has_nontext_content=true` 表示另有图片等非文本块，应回到 raw 视图获取完整结构。`--start` / `--length` 此时按解码文本的 Unicode 字符位置分段，`next_start` 可继续读取。`--view input` 返回输入 JSON。各视图均保留明确的来源定位，不做敏感字段脱敏。

长结果自动按预算分段，也可以显式指定原始 JSON 文本的 Unicode 字符位置：

```powershell
.\bin\sa.exe result -s SESSION_ID --call CALL_ID --start 0 --length 4000
# 下一次使用 next_start；片段在 raw_text 中，各段拼接后得到原始 JSON。
.\bin\sa.exe result -s SESSION_ID --call CALL_ID --budget 0
# budget 0 关闭输出预算；不指定 length 时返回完整内容。
```

读取任意原始消息（包括压缩摘要、工具所在消息、synthetic、system、错误）：

```powershell
.\bin\sa.exe message -s SESSION_ID --message MESSAGE_ID
```

## 搜索

```powershell
.\bin\sa.exe search -s SESSION_ID --query '报错关键词'
.\bin\sa.exe search -s SESSION_ID --query 'timeout|failed' --regex
.\bin\sa.exe search -s SESSION_ID --query 'trace' --tool bash
.\bin\sa.exe search -s SESSION_ID --query 'error' --type tool
.\bin\sa.exe search -s SESSION_ID --query '结果' --type assistant --path 'D:\项目'
.\bin\sa.exe search -s SESSION_ID --query 'completed' --type compaction
.\bin\sa.exe search -s SESSION_ID --reply REPLY_ID --in output --query 'TransportError'
.\bin\sa.exe search -s SESSION_ID --user USER_MESSAGE_ID --in output --query 'error|failed' --regex
.\bin\sa.exe search -s SESSION_ID --in input --query '脚本名'
```

默认搜索原始消息中的 JSON 键和解码后的字符串值，忽略大小写，支持中文与 Windows 路径。`--case-sensitive` 开启大小写敏感匹配。`--tool` 或 `--type tool` 将搜索对象切换为工具 part，覆盖输入和结果；`--tool` 是精确名称匹配。`--path` 是区分大小写的字面子串过滤，不做文件系统路径规范化。命中返回短片段与原始定位，使用 `message` 或 `result` 获取全文。

`--in input|output|all` 限定工具搜索字段，避免命令参数、脚本正文与执行结果互相干扰。`output` 搜索文本输出和错误，不搜索 metadata 或非文本块；默认 `all` 保留完整 part 搜索。`--reply` / `--user` 限定调用区间，二者互斥，并隐含工具搜索；命中会带上 `reply_id`、`user_id`、工具名、记录状态和 `match_field`。`--path` 仍在完整调用上过滤，因此可同时按输入路径过滤、只在输出中匹配关键词。限定工具搜索时，应省略 `--type` 或使用 `--type tool`。

每条命中现在提供 `match_count` 和 `matches`，默认展示前 3 处匹配。每处匹配带 Unicode 字符坐标 `start/end`、上下文片段，以及可直接调用的 `read` 参数；记录还带 `context` 参数查看前后事件。`total` 统计命中的记录数，`match_count` 统计该记录内的匹配数。

高密度匹配只保留有界的位置前缀，避免为巨大输出中的每个重复字符分配坐标数组。`match_count_is_lower_bound: true` 表示 `match_count` 是已确认的数量下界；未出现该标记时为完整计数。仍可通过 `more_matches` 继续深入，或细化查询。

```powershell
.\bin\sa.exe search -s SESSION_ID --call CALL_ID --in output --query 'error|failed' --regex --matches 3
.\bin\sa.exe search -s SESSION_ID --call CALL_ID --in output --query 'error|failed' --regex --matches 3 --match-offset 3
```

`--matches` 范围为 1–100；记录内仍有匹配时提供 `next_match_offset` 和 `more_matches`。按这个参数继续读取，避免只查看首个匹配。`--match-offset` 要求用 `--call` 或 `--message` 固定一条原始记录。`read` 的坐标域与视图一致：output 使用解码输出，input 使用 `input-text`，完整 part/消息使用 `search` 视图。后两者是包含 JSON 键与解码字符串的派生文本；原始 JSON 保留在 raw/input 视图。

## 调查覆盖与来源边界

```powershell
.\bin\sa.exe coverage -s SESSION_ID -s ANOTHER_SESSION_ID
```

`summaries` 提供所选会话的源记录数量、首末 seq、压缩数、源结果截断数、未归属调用、关联会话、非文本块、用户附件和 blob 引用数量。分页 `items` 列出具体来源：父子/fork 会话、任务表和工具 metadata 中明确的 session 引用、metadata 中明确的外部输出路径、截断调用、非文本内容等。

- 关联会话的 `selected` 仅表示本次查询已选入该来源，`exists` 表示数据库里是否存在；存在的来源带 `inspect` 参数，可显式深入。
- 外部输出文件、用户附件和 blob 内容没有自动打开；在任意正文中提到的路径或 session ID 不会被推断成关联。
- `read_tracking: "not_tracked"`：程序不记录 Agent 实际读过哪些响应，也不将加载到内存视为调查完成。
- `historical_completeness` 为 unknown：当前记录不足以证明历史从未删除或遗漏。seq 间隙也不构成删除证据。
- 普通响应中的 `coverage` 是整个所选来源的库存提示，范围可能大于当前 `--reply` / `--user` 查询；通过其中的 `inspect` 展开完整报告。
- 按原始 message/part ID 精确读取单条证据时会跳过整个目录加载，此时 `coverage.counts_evaluated` 为 false，不把未计算的库存误报为零；可通过 `inspect` 单独核对覆盖情况。

## 加载与缓存

OpenCode 的单条 `message` 和 `MESSAGE_ID@PART_INDEX` 形式的 `result` 直接读取对应源记录，不先扫描整段历史；原始工具调用 ID 需要先通过目录映射定位。Codex/Claude 首次建立 JSONL 索引，之后按来源字节范围读取原文。对话先分页，再按需读取所选文本；`calls --full-input` 仅加载当前页的输入参数。概览、上下文和文件操作使用精简目录。搜索逐条读取原文，通常只保留当前页的命中详情；`--limit 0` 则允许保留全部命中详情。

目录缓存只包含消息/事件定位、调用状态、参数摘要、最多 240 字符的对话预览、结构化文件操作和覆盖库存引用，不存储完整工具输出、完整脚本输入或完整长对话。证据正文始终从原始数据库读取。

默认缓存目录为 `%LOCALAPPDATA%\SessionArchaeologist\cache`，可通过 `SA_CACHE_DIR` 环境变量或 `--cache-dir PATH` 覆盖。首次写入时初始化专用目录；已有非空目录必须带有本工具的所有权标记。

| 限制 | 默认值 | 计量方式 |
|---|---|---|
| 磁盘缓存 | 128 MiB | 本工具缓存条目的实际压缩字节数 |
| 内存 LRU | 16 MiB | 编码后的未压缩目录字节数；也限制条目数量 |
| 单条目录 | 8 MiB | 解压后的上限；超大目录直接跳过缓存 |
| 条目数量 | 256 | 每个数据库/session 只保留一个当前目录文件 |
| 闲置过期 | 168 小时 | 按最后访问时间，在下一次维护时清除 |

缓存边界与整个进程内存不同：解析/解压、待写缓存、查询结果和单条源记录仍有临时内存开销。单次查询待写目录的总量也被限制在一个条目上限以内，超过时跳过多余写入。冷加载的峰值还与最大单条消息（含其独立 parts）相关，尚未实现单条巨大 JSON 内部的流式解析。

```powershell
.\bin\sa.exe conversation -s SESSION_ID --cache off
.\bin\sa.exe overview -s SESSION_ID --cache-dir 'D:\sa-cache' --cache-max-mb 64
.\bin\sa.exe overview -s SESSION_ID --cache-memory-mb 8 --cache-entry-mb 4 --cache-ttl-hours 72 --cache-max-entries 100
.\bin\sa.exe overview -s SESSION_ID --profile
```

`--cache off` 完全关闭查询的缓存读写；`--cache-memory-mb 0` 只关闭进程内 LRU，磁盘缓存仍可使用。生成的续读和证据跳转参数会保留缓存配置。CLI 进程退出时释放内存缓存；目录管理器支持在长生命周期调用方中复用。

缓存失效检测覆盖源路径、大小、修改时间和文件头/尾；OpenCode 还包括 WAL，并在读快照前后验证。数据库变化时采取保守失效策略，包括其他 session 的写入；不依赖 session 的更新时间字段，也不逐字节计算整个数据库的哈希。OpenCode 的源读取与正文展开共享只读事务，输出开始前释放；JSONL 固定打开时的文件长度，按原有前缀读取。目录更新覆盖原来的缓存文件，不积累旧 generation。所有来源共享同一组缓存容量限制。

缓存文件带格式版本、大小约束和 SHA-256 校验，采用同目录临时文件加重命名发布；损坏、不兼容、权限错误或缓存写入竞争会回退原始读取。缓存不是证据副本，也不是历史完整性的证明。

### 查看与清理

```powershell
.\bin\sa.exe cache status
.\bin\sa.exe cache prune
.\bin\sa.exe cache clear
.\bin\sa.exe cache prune --cache-dir 'D:\sa-cache' --cache-max-mb 64
```

- 这些命令不需要 session 或原始数据库。`status` 不创建缓存目录，报告实际条目、字节数、临时文件和限制。
- 查询开始及写入时自动维护：清理过期项、遗留临时文件和超大文件，按最近访问顺序淘汰；触及容量/数量上限时回收至约 75%，减少频繁淘汰。
- `prune` 立即执行维护并报告回收字节；`clear` 清除本工具拥有的缓存条目及本进程 LRU，保留所有权标记和锁文件。
- 维护使用操作系统文件锁，进程退出即释放，不依赖容易遗留的锁租约。并发查询可跳过缓存写入；显式维护遇到忙锁会报告重试。
- 清理只删除专用目录内符合本工具命名规则的普通文件，不递归遍历子目录，不跟随符号链接，也不清理原始历史或目录内的其他文件。目录扫描按批次进行，并限制保留的淘汰候选数量。

`--profile` 向 stderr 输出 JSON 诊断，包括加载模式、原文传入 Go 的字节数、解析消息数、目录缓存命中、跳过的超大条目、回收字节和分配量；stdout 仍是正常数据响应。`source_bytes_to_go` 计量正文/文本的传入量，不代表磁盘物理 I/O。初次建立目录有解析和压缩开销，收益主要出现在重复调查。

本机一次三次运行中位数测量（包含 Windows 进程启动，32 MiB 合成历史）：

| 查询 | 优化前 | 新版冷加载 | 新版重复查询 |
|---|---:|---:|---:|
| 浏览对话 | 802 ms | 888 ms | 184 ms |
| 读取单条结果 | 788 ms | 150 ms | 145 ms |

重复浏览时原文传入量为 0；单条结果只读取约 256 KiB 的对应消息。测量随机器和历史结构变化，不是延迟保证。

## 输出与分页

- 数据输出为 JSON，带 `schema_version: "0.2"`。错误以 JSON 写入 stderr，失败退出码为 1；`evidence_changed` 表示续读期间内容发生变化。
- 列表返回 `items`、`total`、`offset`、`next_offset`。
- 默认每页 50 项；使用 `--offset N --limit N` 翻页，`--limit 0` 关闭条数限制。
- 所有数据响应默认限制为 **16000 个 Unicode 字符**，包含 JSON 结构、缩进、转义和末尾换行；这不是 token 估算。`--budget N` 可调整，最小非零值为 2048，`--budget 0` 返回不受预算限制的响应。
- `budget` 给出上限、实际输出字符数和是否因预算缩减；`--limit 0` 只关闭条数限制，字符预算仍然生效。
- 列表优先缩小整条记录的数量，`next_offset` 指向下一条；单条长对话文本会提供 `text_start`、`text_total_characters`、`text_next_start` 和校验哈希。通过 `continuation` 续读即可，无需手动推算。
- `result` / `message` 可使用 `--start` / `--length` 限定字符范围，`partial` 标记当前响应只覆盖原文的一部分。预算自动减小本次长度时也会更新 `next_start`。
- 列表和原文分段在顶层提供 `continuation.command` 和 `continuation.args`；记录内的后续搜索匹配使用 `more_matches`。这是参数数组，不是拼接的 shell 命令。续读期间原文哈希变化会报告错误，应重新开始读取；列表跨命令没有冻结快照。
- 若单条记录含超大 metadata 或复杂非文本结构，会显式使用 `format: "json_fragment"`。按 continuation 读取并拼接各段 `text`，再解析 JSON；该降级保持内容完整，并校验响应哈希。
- `--full-input` 或 `--call-ids` 单条过大时，会明确标记预算导致的省略，并给出 `read_input` / `read_calls`；完整源数据仍可分段读取。
- `source` 包含数据库绝对路径、表、session ID、message ID、原始 seq 和 JSON Pointer；独立 part 行使用 `part_ordinal` 定位。
- 调用/回复条目使用 `MESSAGE_ID@PART_INDEX`。ID 随原始消息和 part 位置保持稳定；跨 fork 会话可能重复，引用时应携带 session ID。

PowerShell 中可以直接执行返回的参数数组：

```powershell
$r = .\bin\sa.exe conversation -s SESSION_ID --budget 6000 | ConvertFrom-Json
if ($r.continuation) {
    $nextArgs = @($r.continuation.args)
    & $r.continuation.command @nextArgs
}
# search 的 matches[n].read、context、more_matches 和 coverage 的 inspect 同理。
```

## 第一版边界

程序只整理现有证据，不调用模型生成结论。保留全部敏感字段。没有创建新的证据数据库或持久搜索索引；可选的精简目录缓存可以随时清理重建。

如果 OpenCode 当时已截断或清理某条工具结果，返回的就是历史中现存的内容和相关 metadata；不会把摘要当作缺失的原文。引用的外部输出文件、附件、blob、子代理会话和 fork 来源尚未自动展开，可从原始结果取得相关标识，再显式传入相应 session。源数据库被移动或消息内容被重写后，来源定位也可能变化。

当前已使用目录缓存、按页展开和原文逐条扫描；尚未实现单条巨大 JSON 内部的流式解析、跨进程持久读快照或追加记录的增量目录更新。
