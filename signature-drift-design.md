# 上游响应签名时间漂移检测 — 设计方案

> 状态：已实现（2026-11-27 修订）　分支：`model-router-910`
>
> **修订说明（以本节为准，下文中关于「流式闸门 / 缓存 / 回放 / 等待上限」的内容已废弃）**
>
> - 不再缓存任何内容。
> - 非流式：签名超出阈值时，本次尝试以所选错误预设的状态码失败（默认 429 限流），由 newapi 原有的重试规则（重试状态码、次数、会话、固定渠道）决定是否重试；重试用完后用户收到该错误。
> - 流式：思考内容照常实时输出；签名在思考块末尾到达并超出阈值时，立即停止读取上游，以 Anthropic 官方文档规定的流内错误结束：`event: error` / `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`（Responses 出口用协议自身的 `response.failed` 事件），**不重试**（官方 SDK 也不重试流内错误）。
> - 覆盖范围：只校验 Anthropic 类型渠道（channel type 14），出口格式包括 Claude / OpenAI / Gemini 与 `/v1/responses`；AWS Bedrock、Vertex、阿里、DeepSeek、MiniMax、自定义等复用 Claude 处理逻辑的渠道不校验。
> - 设置项删除了 `stream_gate_max_buffer_kb`、`stream_gate_max_wait_seconds`、`replay_max_ms`；已保存的旧值会被忽略。
> - 配置页位于「运维 → 签名时间校验」。

## 0. 目标

1. 从上游**最终响应**中提取签名（首期：Claude `thinking.signature` / `signature_delta`），解析出签名内时间。
2. 与本次请求的基准时间（request id 时间）比较得到**漂移值**，超过后台阈值即判定异常。
3. 异常响应**不返回下游**，按现有请求策略（重试次数、会话严格模式、固定渠道等）重试。
4. 被拦截的尝试只对管理员 / root 可见；最终那条使用日志在「详情」左侧显示 ⚠ 标记。
5. 新增飞书通知：每次拦截、以及最终因此失败时推送（newapi 时间 + request id + 漂移值等）。

---

## 1. 签名格式（依据 `D:\七言签名测试脚本\probe_thinking_signature.py`）

解析路径（用 Go 移植脚本里的 `vi` / `pbf` / `decode`，只用标准库）：

```
signature (base64，标准字母表，validate=false)
  └─ 顶层 protobuf
       └─ field 2 (bytes) = envelope
            ├─ field 1 (bytes) = header
            │    ├─ f1  varint  header 版本
            │    ├─ f2  varint  平台位（1=Bedrock；缺失=first-party）
            │    ├─ f5  bytes   摘要
            │    ├─ f6  bytes   模型（或代号）
            │    ├─ f8  bytes   标记
            │    ├─ f11 bytes   身份（workspace uuid / 12 位 AWS 账号）
            │    └─ f21 varint  签发时间 iat —— Unix 秒，UTC   ← 本功能使用的时间
            └─ field 5 (bytes) = 密文
```

- 签名时间 = header `f21`，**精度到秒**。漂移阈值按秒设置，判定时预留 ±1 s 的取整误差。
- 解析失败的几种情况与脚本一致：base64 失败 / 顶层不是 protobuf / 缺 envelope / 缺 header / header 中**没有 f21**。是否拦截由 `decode_failure_action` 决定（默认 `pass`，只计数）。
- 与脚本的一个差别：脚本在流式下把**所有** `signature_delta` 拼成一个串（只适合单个 thinking 块）。网关里要**按 `content_block` 的 index 分别拼接**，交错思考时会有多段签名。
- 非流式下除了 `content[].signature`，也兼容脚本里检查的 `content_block_start.content_block.signature`（少数上游在块开头就给出完整签名）。
- 首期用 observe 模式跑一段时间，统计 f21 的缺失率和漂移分布，再确定阈值并切换到 enforce。
- 同一个 header 里的平台位（f2）、身份位（f11）、与 `message.id` 前缀（`msg_01` / `msg_bdrk_` / `msg_vrtx_`）是否一致，可以在 P3 作为「签名来源不一致」检测项加入，记录方式与漂移相同。本期只解析、记录到 admin_info，不参与拦截。

---

## 2. 现状梳理（与本功能相关的代码）

| 环节 | 位置 | 说明 |
|---|---|---|
| request id 生成 | `common/utils.go:243-258` | `UTC yyyyMMddHHmmss + 9 位纳秒 + 8 位 hex 前缀 + 8 位随机`，前 23 位即接收时间（UTC，纳秒精度） |
| 重试主循环 | `controller/relay.go:192-260` | `for retry <= common.RetryTimes`，每次 `getChannel` → `ClaudeHelper/relayHandler` → `DecideRelayRetry` |
| 重试决策（请求策略） | `service/relay_error.go:20` `DecideRelayRetry` | 严格会话、固定渠道、SkipRetry、预算耗尽、状态码区间 |
| 策略事件记录 | `service/request_policy.go` | `RecordPolicyFailure` / `PolicyEvent`，写入日志 admin_info |
| Claude 非流 | `relay/channel/claude/relay-claude.go:361` `HandleClaudeResponseData` | 解析后才写回客户端，可在写之前校验 |
| Claude 流 | `relay-claude.go:89` `HandleStreamResponseData` / `:337` `ClaudeStreamHandler` | 每个 SSE 事件解析后立即写回 |
| 流心跳 | `relay/helper/common.go:89` `StartStreamKeepAlive` | 心跳会提前提交 200 头；现有代码已支持「头已提交后继续在流里报错」 |
| 计费 | `relay.PrepareRequestBilling` / `RefundFailedRequestBilling`（`controller/relay.go:180-186`） | 预扣在循环外，失败整体退款；单次尝试失败不结算 |
| 错误日志 | `service/relay_error.go:76` `RecordErrorLog` | `LogTypeError`，**普通用户可见**（`model/log.go:608` `GetUserLogs` 不过滤类型） |
| 管理员字段 | `other.admin_info` | `formatUserLogs` 对普通用户剥离，已有 `quota_saturation` 先例 |
| 通知 | `service/user_notify.go` | email / webhook / bark / gotify，无飞书 |
| 前端日志列 | `web/src/features/usage-logs/components/columns/common-logs-columns.tsx:815`（Details 列） | `:127` 已有 admin-only 的 `quota_saturation` 标记先例 |
| 请求策略设置页 | `web/src/features/system-settings/request-policies/` | 新设置放这里 |

---

## 3. 后端设计

### 3.1 新增模块 `service/signature_drift/`（或 `service/signature_drift.go` + decoder 文件）

```go
type SignatureSample struct {
    Source    string // "claude.thinking" / "claude.redacted_thinking" / ...
    Raw       string // 原始签名（日志中只存前后各 8 位 + 长度 + sha256 前 12 位）
    BlockIdx  int
}

type DriftResult struct {
    Checked      bool
    SigTime      time.Time
    BaseTime     time.Time      // 基准时间
    BaseSource   string         // "request_id" | "attempt_start"
    DriftMs      int64          // SigTime - BaseTime，可正可负
    Exceeded     bool
    Direction    string         // "early"(签名早于基准) | "late"
    DecodeError  string         // 解析失败原因（不判异常，见策略）
}

type SignatureTimeDecoder interface {
    Name() string
    Decode(raw string) (time.Time, error)
}
```

- 注册表 `decoders map[string]SignatureTimeDecoder`，设置项选择使用哪个（或按渠道类型/渠道 ID 指定）。
- 内置 decoder `claude_envelope_v1`：按 §1 的路径解析，取 header f21 作为签发时间（Unix 秒）。路径与字段号写成常量，格式变化时新增 decoder 即可。
- 提供管理员调试接口 `POST /api/signature_drift/decode`（RootAuth）：粘贴签名 + request id，返回解析时间与漂移，用于校准。

### 3.2 漂移计算

- **基准时间**：从 request id 前 23 位解析（`20060102150405` + 9 位纳秒，UTC）。解析失败则退回 `ContextKeyRequestStartTime`。
- ⚠ **重试时的注意点**：同一请求的所有重试共用一个 request id。第 3 次重试时，签名时间天然比 request id 晚「前几次尝试的耗时」，会被误判为漂移。因此设置项提供：
  - `base_time = attempt_start`（**推荐默认**）：每次尝试开始时记录 `attemptStartedAt`，与之比较；
  - `base_time = request_id`：严格按 request id 时间比较（就是你描述的规则）。
  - 日志里**两个漂移值都记录**，飞书通知中显示与 request id 的漂移（符合你的要求），并附上本次尝试的漂移。
- **拦截依据只有一条：|漂移| 超出后台设定的偏差值**（解析失败默认放行）。**判定**（阈值单位秒，可配置）：
  - `drift < -max_early_seconds` → 异常（签名比请求还早，典型的缓存/重放响应）；
  - `drift > max_late_seconds + 本次尝试耗时` → 异常（签名时间晚于响应结束过多，时间来源不可信）。
  - 只设一个「最大偏差」时，两个方向共用 `max_drift_seconds`。
- 一个响应中有多个签名（多段 thinking / 交错思考）时，取 |drift| 最大者判定，全部记录。

### 3.3 拦截点

**非流式**（`HandleClaudeResponseData`）：在 `common.Unmarshal` 之后、写回客户端之前，遍历 `content[]` 中 `type=thinking` 的 `signature`，调用校验；异常则直接返回 `NewAPIError`（见 3.4），不写任何字节。

**流式**（`HandleStreamResponseData`）——采用「首签名闸门」：

1. 请求开启了 thinking 且本渠道启用检测时，`ClaudeResponseInfo` 增加 `gate *signatureGate`。
2. 闸门关闭期间，所有待写给客户端的事件（`message_start`、`content_block_start/delta` 等）**先进内存缓冲**，不写出；心跳照常（只写 ping，不影响重试）。
3. 收到第一个 thinking 块的 `signature_delta` 并在 `content_block_stop` 时拼完整签名 → 校验：
   - 通过 → 按顺序 flush 缓冲，闸门打开，后续事件直通；
   - 异常 → 丢弃缓冲、停止读取上游（`sr.Stop(err)`），返回 3.4 的错误触发重试；
   - 首个非 thinking 块（`text`/`tool_use`）先出现，说明没有思考签名 → 直接 flush 放行。
4. 思考缓存**默认不设上限**（`stream_gate_max_buffer_kb = 0`），签名到达前的思考内容全部保留，签名通过后完整发给用户，不会丢失任何内容。单个请求的缓存大小天然受模型最大输出长度限制（`max_tokens`，Claude 最多约 12.8 万 token，约 2～3 MB），所以不设上限也不会无限增长。如服务器内存紧张，可在前端填一个上限；超过时也不是丢弃，而是把已缓存内容原样发给用户、放弃本次校验并标黄。
**Claude 流式事件顺序**（闸门成立的前提）：

```
message_start
content_block_start  index=0 type=thinking      ← 思考块永远排在最前
content_block_delta  thinking_delta × N         ← 思考文字
content_block_delta  signature_delta            ← 签名：在「思考块」末尾，不是整个响应末尾
content_block_stop   index=0
content_block_start  index=1 type=text          ← 正文从这里开始
...
message_stop
```

- 请求体没有开启 thinking（`thinking` 缺失或 `type=disabled`）→ 闸门根本不启用，事件直通。
- 开启了 thinking 但模型这次没思考（adaptive 下常见）→ 第一个 `content_block_start` 就是 `text`/`tool_use`，此时立即放行。等待的只有 `message_start` 到第一个块之间的几十毫秒。
- 交错思考（tool_use 之后再思考）的 thinking 块不在最前面，见第 5 点。

**对耗时和流式体验的影响**（闸门的代价）：

| 指标 | 影响 |
|---|---|
| 总耗时 | 不增加。只是把事件暂存，签名解析是微秒级 |
| 正文首字时间 | **不变**。上游本来就要思考完才开始输出正文，签名在正文第一个字之前已经到达 |
| 思考文字 | 不能实时滚动，签名到达后一次性出现（唯一的体验损失） |
| 首字节时间 | 推迟约「思考时长」，期间只有 ping |
| 不带 thinking 的请求 | 零影响 |
| 连接超时 | 见下文「心跳」 |
| 拦截发生时 | 用户等待 = 被丢弃那次的思考时长 + 重试那次的时长（这是拦截本身的成本，与是否缓冲无关） |

**能否消除思考文字的延迟**：在「可以撤回已发内容」的前提下无法消除。思考文字一旦发给客户端就撤不回，重试时客户端会看到两段不同的思考，或收到两个 `message_start` 导致协议错乱。可用的缓解手段：

1. **按思考展示方式区分**：如果请求选择了不返回思考文字（thinking_delta 为空，只有签名），闸门对用户**完全无感**。只对需要展示思考文字的请求产生延迟。具体字段以实现时对照上游 API 文档为准。
2. **按渠道/模型/令牌选择模式**（设置项 `stream_gate_mode`）：
   - `gate`（默认，可拦截）：上面的行为。
   - `observe`（不延迟）：完全不缓冲，签名到达后只做标记 + 飞书通知，**无法拦截与重试**。适合可信渠道，或对思考实时展示敏感的用户/令牌。
   - `strict_full_buffer`（全部拦截）：整个响应缓冲到结束，正文也失去流式，只建议对少数高风险渠道开启。
3. **按渠道风险自动切换**（P3）：渠道近期拦截率为 0 时自动用 `observe`，出现拦截后在一段时间内切换为 `gate`。

**降低用户感知的优化**：

- **思考加速回放**：签名通过后，不一次性倾倒缓冲，而是按原 delta 顺序快速回放，总时长压缩到 `replay_max_ms`（默认 1500 ms，按缓冲字数分配节奏）。回放期间上游正文继续接收、排在后面。代价：正文首字最多推迟 `replay_max_ms`；设为 0 即一次性倾倒。
- **签名通过前，任何字节都不发给客户端**（包括消息开头事件），保证：
  - 客户端看到的消息 ID、模型、usage 全部来自最终通过的那次尝试，与我方日志一致；
  - 最终失败时，客户端收到的是正常的 HTTP 错误状态码（502 等），而不是「200 + 流内错误」。
- 已否决：提前发开头事件（会导致消息 ID 与日志不一致、最终失败时状态码变 200）；对冲请求（成本翻倍）；为减少拦截而改动选渠道逻辑（见 §3.4）。
- 不做的事：不在等待期间伪造思考文字（会被客户端保存进对话历史，下一轮带回上游导致签名校验失败）；不提前发出 thinking 的 `content_block_start`。

**日志对账**：下游与我方对账统一用 newapi 的请求 ID（响应头 `X-Oneapi-Request-Id`，错误信息里也带）。另外在消费日志 `other` 中记录最终尝试的上游消息 ID（`upstream_message_id`，用户可见，与客户端收到的一致）；被拦截尝试的上游消息 ID 只写在 type=8 拦截日志和 `admin_info` 里。

**心跳与状态码的取舍**（重要）：

- HTTP 状态码是响应的第一行，**任何心跳一旦发出，状态码就固定为 200**，之后失败只能在流里报错。
- 现状：读上游流的阶段，`relay/helper/stream_scanner.go` 对所有出口格式按「Ping 间隔」发 `: PING`（需开启 `PingIntervalEnabled`）；Claude 出口还会在请求开始时就启动心跳（`controller/relay.go` `StartStreamKeepAlive`）。也就是说，**开启 Ping 时，现在的 newapi 最终失败就已经是「200 + 流内错误」**。
- 本功能**不改变心跳行为**：不强制开启、不扩展到其他格式，跟随现有 Ping 设置。由此产生两种情况：

| 系统 Ping 设置 | 闸门期间 | 最终失败时客户端收到 | 风险 |
|---|---|---|---|
| 开启 | 有心跳，连接不会空闲断开 | 200 + 流内错误（与现状相同） | 无新增 |
| 关闭 | 思考期间完全没有字节 | 502 等正常错误状态码 | 思考时长超过客户端空闲超时（常见 60～600 s）时，客户端会先断开 |

  **决定：Ping 保持关闭**（也是 newapi 默认值，`general_setting.go` 中 `PingIntervalEnabled: false`）。最终失败时客户端收到正常错误状态码。

  **与原有重试一致，不额外设等待上限**：newapi 原有重试也是在给客户端发出任何数据之前进行，重试期间客户端同样收不到数据，原设计没有对这段等待设上限（只有上游空闲超时 `STREAMING_TIMEOUT`，默认 300 s）。本功能沿用这一点：被拦截的尝试和普通失败的尝试一样，只是失败得更晚（要等思考结束才知道）。`stream_gate_max_wait_seconds` 默认 0（不启用）；如需防止客户端空闲超时，可填一个从请求开始累计的上限，到达后放行并标黄。

5. 闸门打开后的后续签名（交错思考）**只能标记+通知，无法再拦截**（已发给客户端）。如需全部拦截，提供 `strict_full_buffer` 开关：整个响应缓冲到 `message_stop` 再发（代价是流式变成伪流式，只建议对特定渠道开启）。

**其他路径**：

- 透传 / 选择字段透传模式（`native_response_committed`、最近提交的 selected-field pass-through）：在透传 writer 上加同样的闸门包装；如果某种透传模式无法缓冲，则该路径只做「标记+通知」，并在设置页说明。
- OpenAI 格式出口（Claude→OpenAI 转换）、Gemini 出口：闸门放在「解析上游事件」这一层，与出口格式无关，可复用。
- Realtime / WebSocket：不支持，跳过。
- 扩展：Gemini `thoughtSignature`、Responses `encrypted_content` 后续只需新增 `SignatureSample` 提取器。

### 3.4 错误与重试（复用请求策略）

- 新增错误码 `types.ErrorCodeSignatureTimeDrift = "signature_time_drift"`，状态码 502，类型 `upstream_error`，**不带** SkipRetry，**不是** ChannelError。
- `DecideRelayRetry`（`service/relay_error.go:20`）中，在「严格会话 / 固定渠道 / SkipRetry / 预算耗尽」这些检查**之后**、状态码区间判断**之前**插入：

  ```go
  if err.GetErrorCode() == types.ErrorCodeSignatureTimeDrift {
      return PolicyDecision{Action: "retry", Reason: "signature_time_drift", Source: "signature_check"}
  }
  ```

  这样重试次数（`common.RetryTimes`）、严格会话、固定渠道等规则全部沿用现有请求策略，而且不受「重试状态码区间」配置的影响。
- **重试完全沿用 newapi 原有逻辑**：选渠道（优先级、权重、会话亲和）、重试次数、跨分组重试都不做任何改动，签名漂移错误只是作为「可重试错误」交给原有流程。原因：思考签名与签发它的上游账号绑定，多轮对话中客户端会把上一轮的签名带回来，如果为了避开问题渠道而换到别的渠道，带回的签名可能在新渠道校验失败。只有一个渠道时，原有逻辑会重试回同一渠道；重试次数用完仍超出阈值则按「最终失败」处理。
- 不触发自动禁用渠道（`ShouldDisableChannel` 对该错误码返回 false），不改变渠道状态。
- `RecordPolicyFailure` 记录的事件 `ErrorSource="signature_check"`，在现有「请求决策流程」详情里能直接看到。

### 3.5 计费

- 被拦截的尝试返回错误，**不进入结算**，用户不扣费；最终成功的那次正常结算；最终失败由 `RefundFailedRequestBilling` 全额退还预扣。现有链路已满足，不需要改计费代码。
- 被拦截尝试的上游 usage（我方实际向上游付出的成本）写入拦截日志 `admin_info.signature_drift.upstream_usage`，只用于成本核算，**不计入用户额度、不计入看板统计**。
- **按用户筛选费用时不会算入**：日志页的「用量 / RPM / TPM」统计（`model/log.go:742` `SumUsedQuota`）和 `SumUsedToken`（`:784`）都只统计 `type = 消费`；数据看板的 `quota_data` 只在写消费日志时累加（`model/log.go:412,478`）；用户余额 `used_quota` 只在结算时变化。拦截日志是 type=8 且 `quota=0`，上游用量只放在 `admin_info` 里，所以这三处都不会计入。实现时加一条测试锁住这一点。
- **拦截日志展示「本应消费金额」**：拦截发生时按本次尝试的上游 usage 和当前价格算出金额，存入 `admin_info.signature_drift.would_be_quota`（只用于展示，不写 `quota` 字段）。管理员日志页的「费用」列对 type=8 显示为灰色带删除线的金额 + 「未计费」标签。
- 管理员按用户筛选时：类型选「全部」时列表里会出现 type=8 的拦截行（可以看到本应消费金额），但页面顶部的「用量」合计、数据看板、用户余额都**不包含**它。用户最终成功的那次请求正常计费一次。
- 管理员如果需要看「被拦截浪费的上游成本」，在日志页把类型筛选为「签名拦截」，或在 P3 增加单独的统计卡片，与用户费用分开展示。
- 需确认流式闸门丢弃缓冲时，`claudeInfo.Usage` 不会被带到下一次尝试（每次尝试新建 `ClaudeResponseInfo`，当前已经满足，加测试锁住）。

### 3.6 日志与可见性

**a) 被拦截尝试的日志（只给管理员看）**

- 新增 `model.LogTypeSignatureIntercept = 8`（无需改表）。
- 被拦截时**不走** `RecordErrorLog`（它是用户可见的错误日志），改为写一条 type=8 的日志，user_id / token / 渠道 / 模型照常填写，以便管理员按用户筛选。
- `GetUserLogs`、用户侧统计（`SumUsedQuota` 等）、用户导出、按 token 查询（`GetLogByTokenId`）都加上 `type <> 8` 过滤；管理员查询（`GetAllLogs`）正常返回。
- `other` 内容（全部放在 `admin_info.signature_drift` 下）：
  ```json
  {"attempt":2,"channel_id":140,"sig_time":"...","base_time":"...",
   "drift_ms_request_id":-372000,"drift_ms_attempt":-371200,"threshold_s":120,
   "direction":"early","sig_fingerprint":"ab12…ef90/len=344/sha=1f3c9a0b77de",
   "decoder":"claude_envelope_v1","stream":true,"upstream_usage":{...}}
  ```

**b) 下游用户看到的最终日志**

- 重试后成功：正常的 consume 日志；`admin_info.signature_drift = {intercepted:2, attempts:[…摘要…], final:"passed"}`，普通用户的这部分会被剥离。
- 最终失败：仍写用户可见的 error 日志，但返回给用户的错误信息与日志 content 都使用**通用文案**，不暴露签名、漂移等信息；`admin_info.signature_drift.final = "failed"`。

**最终失败时返回给下游的错误**：

- 内部错误码 `signature_time_drift` 只在重试循环内使用。重试结束、准备返回给客户端前，按所选预设换成固定的通用错误（默认「上游不可用」：HTTP **502**，`code = bad_response`，`type = upstream_error`，即现有常量 `types.ErrorCodeBadResponse` / `ErrorTypeUpstreamError`）。原因：OpenAI 格式的错误体会带上 `code` 字段（`relaykit/types/error.go` `ToOpenAIError`），不替换就会把 `signature_time_drift` 暴露给用户。
- 文案在前端可设置（`final_error_preset` + `final_error_message`，见下方预设表），默认中文「上游服务暂时不可用，请稍后重试」/ 英文 "Upstream service temporarily unavailable, please try again later"，按请求语言走后端 i18n（`i18n.T`）。末尾由现有逻辑自动追加 `(request id: …)`，方便用户拿请求 ID 找我们对账。
- Claude 格式：
  ```json
  HTTP 502
  {"type":"error","error":{"type":"api_error","message":"上游服务暂时不可用，请稍后重试 (request id: 20261125143110335558362826…)"}}
  ```
- OpenAI 格式：
  ```json
  HTTP 502
  {"error":{"message":"上游服务暂时不可用，请稍后重试 (request id: 20261125143110335558362826…)","type":"upstream_error","code":"bad_response"}}
  ```
- 用户可见的错误日志 content 也是同一句通用文案；拦截次数、漂移值、每次尝试的渠道只在管理员可见的 `admin_info` 和 type=8 拦截日志里。
- 预扣额度全额退还，用户不扣费。

**可选的错误预设**（前端下拉框 `final_error_preset`，默认 `bad_gateway`；选中后文案可再改，留空则用预设默认文案）。状态码、type、code 由预设固定，**不允许填入任何与签名相关的代码或文字**（保存时校验文案，含「签名 / 漂移 / signature / drift」等词拒绝保存），返回内容中只有预设值 + 文案 + request id。

| # | 预设 key | 名称 | HTTP | Claude 格式 `error.type` | OpenAI 格式 `type` / `code` | 默认文案（中 / 英） | 客户端表现 |
|---|---|---|---|---|---|---|---|
| 1 | `overloaded` | 服务繁忙 | Claude 529 / OpenAI 503 | `overloaded_error` | `server_error` / `service_unavailable` | 服务繁忙，请稍后重试 / Overloaded | 与 Anthropic 官方 Overloaded 一致；Claude Code 自动退避重试，最不易引起怀疑 |
| 2 | `bad_gateway` | 上游不可用（默认） | 502 | `api_error` | `upstream_error` / `bad_response` | 上游服务暂时不可用，请稍后重试 / Upstream service temporarily unavailable, please try again later | SDK 对 5xx 自动重试 |
| 3 | `service_unavailable` | 服务暂不可用 | 503 | `api_error` | `server_error` / `service_unavailable` | 服务暂时不可用，请稍后重试 / Service temporarily unavailable, please try again later | SDK 自动重试 |
| 4 | `internal_error` | 服务器内部错误 | 500 | `api_error` | `server_error` / `internal_error` | 服务器内部错误，请稍后重试 / Internal server error, please try again later | SDK 自动重试 |
| 5 | `gateway_timeout` | 上游超时 | 504 | `api_error` | `upstream_error` / `timeout` | 上游响应超时，请稍后重试 / Upstream request timed out, please try again later | SDK 自动重试；长思考后失败时显得合理 |
| 6 | `incomplete_response` | 响应不完整 | 502 | `api_error` | `upstream_error` / `bad_response` | 上游返回不完整，请重试 / Incomplete response from upstream, please retry | SDK 自动重试；语义贴近「拿到了但不能用」 |
| 7 | `rate_limited` | 请求过多（慎用） | 429 | `rate_limit_error` | `rate_limit_error` / `rate_limit_exceeded` | 请求过于频繁，请稍后重试 / Too many requests, please try again later | SDK 会退避重试；**但会让用户以为是自己的额度/频率问题**，并可能触发客户端降速 |
| 8 | `custom` | 自定义 | 管理员在 500 / 502 / 503 / 504 / 529 中选 | 按状态码自动对应（529→`overloaded_error`，其余→`api_error`） | 按状态码自动对应（同上表） | 管理员填写（必填） | 只开放 5xx，保证客户端自动重试 |

实现要点：
- 预设表写死在后端代码中（`signature_drift_error_presets.go`），前端从接口读取列表渲染下拉框，新增预设只改后端一处。
- 默认文案走后端 i18n（zh-CN / zh-TW / en），按请求语言返回；管理员改过的文案原样返回、不翻译。
- 设置页下拉框旁显示所选预设在 Claude / OpenAI 两种格式下的完整返回示例（只读预览），保存前可以看到用户实际会收到什么。
- 无论选哪个预设，日志、飞书、管理员详情里记录的仍是真实原因（`signature_time_drift`），只有返回给下游的内容被替换。

不提供的选项：「无可用渠道」等 newapi 现有文案（会暴露分组/渠道配置，且让用户以为是配置问题）；400 / 401 / 403 等 4xx（会让用户以为是自己请求或密钥有问题，且客户端不会自动重试）。

**c) 存储**：签名原文不入库（体积大且可能敏感），只存指纹；如需原文排查，走现有 diagnostic capture。

### 3.7 飞书通知

新增 `service/feishu_notify.go` + 设置 `feishu_notify_setting`：

| 字段 | 说明 |
|---|---|
| `enabled` | 总开关 |
| `webhook_url` | 飞书自定义机器人 webhook，只接受 `https://open.feishu.cn/` 或 `open.larksuite.com` |
| `secret` | 签名校验密钥（可选）。签名方式：`base64(HmacSHA256(key=timestamp+"\n"+secret, msg=""))`，请求体带 `timestamp`、`sign` |
| `events` | `signature_drift_intercept`、`signature_drift_final_failure`（预留其他事件） |
| `rate_limit_per_minute` | 超过后合并为一条汇总消息（「过去 1 分钟又拦截 N 次」），防止刷屏 |
| `timezone` | 消息里 newapi 时间使用的时区，默认使用服务器时区 |

- 发送走 `protected_fetch_client`（防 SSRF），使用 `gopool.Go` 异步发送，失败重试 2 次，**不阻塞请求**。
- 消息格式使用 interactive 卡片（降级为 text）：

  ```
  【签名时间漂移拦截】
  请求时间(newapi)：2026-11-25 22:31:13.335 (UTC+8)
  请求 ID：20261125143110335558362826 8d9d6CTh89…
  漂移偏差：-372.0 s（签名早于请求；阈值 ±120 s）
  本次尝试漂移：-371.2 s
  渠道：#140 EVE企业官渠 ｜ 模型：claude-fable-5 ｜ 第 2/4 次尝试
  处理：已拦截，正在重试
  ```

  最终失败的消息标题为「【签名时间漂移 · 最终失败】」，列出每次尝试的渠道与漂移，以及失败原因（重试次数耗尽 / 严格会话不允许重试 / 没有可用渠道）。
- 设置页提供「发送测试消息」按钮（`POST /api/feishu/test`，RootAuth）。
- 二期可选：在 `dto.NotifyType` 中增加 `feishu`，让用户的额度预警等也能发飞书（复用同一个 sender）。

### 3.8 设置项 `signature_drift_setting`（注册到 `config.GlobalConfig`）

| 字段 | 默认值 | 说明 |
|---|---|---|
| `enabled` | false | 总开关 |
| `mode` | `observe` | `observe` 只标记+通知；`enforce` 拦截+重试 |
| `base_time` | `attempt_start` | `attempt_start` / `request_id` |
| `max_early_seconds` | 120 | 签名早于基准的允许值 |
| `max_late_seconds` | 120 | 签名晚于（基准 + 本次耗时）的允许值 |
| `decoder` | `claude_envelope_v1` | 解析器 |
| `decode_failure_action` | `pass` | `pass` / `flag` / `block`（解析失败时的处理） |
| `channel_ids` / `channel_types` / `models` | 空=全部 | 生效范围 |
| `stream_gate_max_buffer_kb` | 0（不限制） | 单个请求在等签名期间暂存的思考内容上限（不是签名本身的大小）。超过时把已缓存内容完整发给用户、放弃校验并标黄，不丢内容 |
| `stream_gate_max_wait_seconds` | 0（不启用） | 流式闸门等待上限 |
| `strict_full_buffer_channel_ids` | 空 | 对这些渠道整段缓冲 |

**以上全部设置项都在前端设置页可改，代码里只有默认值**，保存后即时生效（走现有 `config.GlobalConfig` + options 表，不需要重启）。写入时校验（`controller/option.go` 中的 `ValidateXxx`）：阈值 0 < x ≤ 86400；`stream_gate_max_buffer_kb` 为 0（不限制）或 64 ≤ x ≤ 65536；`stream_gate_max_wait_seconds` 0 ≤ x ≤ 3600；枚举合法。

---

## 4. 前端设计

1. **使用日志 Details 列**（`common-logs-columns.tsx:815`）：当 `isAdmin && other.admin_info.signature_drift` 存在时，在详情文字**左侧**显示 ⚠ 图标：
   - 红色：本请求发生过拦截并重试（`intercepted > 0`），或最终因此失败。
   - 黄色：漂移**超出阈值**，但响应**已经发给了用户**，没有拦截。只有三种情况会出现黄色：
     1. 处于 observe 模式（只标记不拦截）；
     2. 流式闸门已放行后，交错思考中后续的签名才超出阈值；
     3. 闸门因缓冲或等待超过上限而提前放行，事后校验才发现超出阈值。
   - 解析失败（没有 f21 等）不显示叹号，只计数；`decode_failure_action=flag` 时显示灰色。
   - 悬浮提示：「签名时间漂移：拦截 2 次，最大偏差 -372.0s，阈值 ±120s」。复用 `:127` `quota_saturation` 的实现方式与现有 Tooltip 组件。
2. **详情弹窗**（`details-dialog.tsx`）：新增「签名校验」区块，列出每次尝试的渠道、签名时间、基准时间、两个漂移值、处理结果。
3. **筛选**（仅管理员）：
   - 「所有类型」下拉框新增「签名拦截」（type=8）：只列出被拦截的尝试，可再叠加用户名、渠道 ID、模型、时间范围。
   - 新增「签名异常」下拉框：`全部 / 有拦截（红）/ 仅标记（黄）`，作用于消费和错误日志，找出最终发给用户、但过程中有过拦截或超阈值的请求（后端按 `other LIKE '%"signature_drift"%'`，二期如有性能问题再加索引列）。
   - 「请求 ID」输入框（已有）：输入飞书通知里的请求 ID，管理员可以看到这个请求的所有行（各次被拦截的尝试 + 最终的消费/错误日志）；普通用户只能看到最终那一行。
   - 这几种筛选下，顶部「用量」合计都只统计消费日志，所以筛选「签名拦截」时合计为 0；拦截行的本应消费金额在 P3 的统计卡片中单独汇总。
4. **设置页**：`system-settings/request-policies/` 新增「签名时间校验」卡片，§3.8 表中每一项都有对应输入框（包括「单请求思考缓存上限」（数字输入框 + KB/MB 单位下拉，默认 0 = 不限制，后端统一按 KB 存储）「累计等待上限（秒，0 = 不启用）」），每项旁边附一句说明；`system-settings/integrations/`（或 operations）新增「飞书通知」卡片，带测试按钮。
5. 所有新增文案按 `web/AGENTS.md` 补齐 7 个语言文件。

---

## 5. 时序

```
Client ──req──▶ newapi (request id: 20261125143110335…)
                  │ PrepareRequestBilling（预扣）
                  ├─ 尝试1 → 渠道A → 上游响应（闸门缓冲）
                  │        签名解析 → drift=-372s > 120s ✗
                  │        丢弃缓冲 / 写 type=8 日志 / 飞书「拦截」
                  │        DecideRelayRetry → retry(signature_time_drift)
                  ├─ 尝试2 → 渠道B → drift=+0.8s ✓ → flush → Client
                  │        结算；consume 日志 admin_info.signature_drift={intercepted:1}
                  └─ （若尝试次数耗尽）→ 退款 → 通用错误 → 飞书「最终失败」
```

---

## 6. 测试计划

- `signature_drift` 单测（table-driven，testify）：request id 时间解析、两种基准、正/负漂移边界、多签名取最大值、解析失败的三种处理。
- `relay/channel/claude/relay_claude_test.go` 扩展：
  - 非流：异常时不写响应体、返回 `signature_time_drift`；
  - 流：闸门在拦截时客户端只收到 ping；通过时事件顺序完整；没有 thinking 时立即放行；缓冲超限时放行并标记 unchecked。
- `service/relay_error_test.go`：新错误码在严格会话、固定渠道、预算耗尽时返回 stop，其他情况返回 retry。
- 日志：type=8 不出现在 `GetUserLogs`、用户统计、用户导出中；管理员可见。按 AGENTS.md 要求，`model/log.go` 查询的改动需要在 SQLite / MySQL / PostgreSQL（以及 ClickHouse 日志库）上实测。
- 飞书：签名计算对照官方示例；限流合并逻辑。
- 前端：⚠ 标记只在 admin 且字段存在时渲染（参考 `__tests__/reject-reason.test.tsx`）。

---

## 7. 分期

| 期 | 内容 |
|---|---|
| P0 | 移植脚本解析逻辑为 Go decoder（用脚本输出做对照测试）；调试解析接口 |
| P1 | 检测 + observe 模式 + admin_info 标记 + 前端 ⚠ + 飞书通知 |
| P2 | enforce 模式：非流拦截、流式闸门、重试决策、type=8 日志与用户侧过滤 |
| P3 | 透传路径、Gemini/Responses 签名、渠道拦截率统计（只统计展示，不影响选渠道）、用户级飞书通知 |

## 8. 风险

- **签名格式变更（如 f21 字段号变化或缺失）**：decoder 可插拔 + `decode_failure_action=pass` 兜底 + 解析失败率告警。
- **时钟偏差**：服务器需要开启 NTP；可设全局偏移校正 `clock_offset_ms`。
- **流式首字延迟**：闸门会把 thinking 阶段的输出延迟到第一个签名出现；需要在设置页说明，并支持按渠道/模型启用。
- **成本**：被拦截的尝试我方仍需向上游付费，所以拦截日志里记录了上游 usage，便于对账。

---

## 9. 签名复用检测（设计稿，未实现）

### 9.1 要抓的是什么

上游**响应**里出现了一个**以前出现过的签名**。正常情况下每次生成的思考签名都不一样（签名里带密文和签发时间，同一段思考不会签出两次一样的），所以同一个签名第二次出现，说明上游把旧的响应（含思考块）缓存或重放给了我们。

- 只检查**上游响应**里的签名。**请求**里带回的签名（多轮对话时客户端会把上一轮的思考块原样带回）是合法重复，不记录、不检查。
- 前提要先验证：开启后先用“仅观察”跑一段时间，确认正常流量里重复数为 0，再开拦截。

### 9.2 和时间漂移检测的关系（决定了只需要存很短时间）

被重放的签名带着**原来的签发时间**（f21 在签名内部、受签名保护，改不了）。所以：

- 重放的是**超过“允许偏早”时长**的旧签名 → 时间漂移检测已经能拦下。
- 重放的是**在“允许偏早”时长之内**的新签名（例如上游把 1 分钟前的响应缓存后发给另一个请求）→ 漂移检测拦不住，**这正是复用检测要补的空档**。

因此复用库只需要保存“允许偏早”时长 + 余量 内签发的签名：

```
保留时长 = max(允许偏早秒数, 最小保留) + 余量
  默认：允许偏早 120 s → 保留 10 分钟（最小保留 10 分钟）
  若允许偏早设为“不设限” → 用单独设置的保留时长（默认 24 小时）
```

更早的签名不需要存：它再出现时，漂移检测会先拦下来。

### 9.3 存什么（每条约 60～100 字节）

| 内容 | 大小 | 说明 |
|---|---|---|
| 指纹 | 8 字节 | 完整签名做 SHA-256，取前 8 字节（64 位）。100 万条时误判概率约 5×10⁻¹⁴，可以忽略 |
| 首次出现的请求 ID | 约 40 字节 | 报“复用”时能指出它最早出现在哪个请求、哪个渠道，方便排查 |
| 首次出现的渠道 ID | 4 字节 | 同上 |

**不存签名原文**（几百字节到几 KB）。原文需要时去日志抓取里找，日志里已经有签名指纹可以对照。

### 9.4 存在哪里

| 部署 | 存储 | 每条开销 |
|---|---|---|
| 开了 Redis（多节点必须） | Redis 字符串键：`sigr:<8 字节指纹>`，值 = 渠道 ID + 请求 ID，带过期时间 = 保留时长 | 约 90～110 字节（含 Redis 自身开销） |
| 没有 Redis（单节点） | 进程内存：`map[uint64]{时间, 渠道, 请求ID}` + 按时间排序的过期队列 | 约 70 字节 |

多节点但没开 Redis 时，每个节点只能看到自己收到的签名，跨节点的复用查不到；设置页给出提示。

**容量估算**（按 Redis，每条 100 字节）：

| 带思考的请求量 | 保留 10 分钟 | 保留 24 小时 |
|---|---|---|
| 10 次/秒 | 6,000 条 ≈ 0.6 MB | 86 万条 ≈ 86 MB |
| 100 次/秒 | 6 万条 ≈ 6 MB | 864 万条 ≈ 864 MB |

默认的 10 分钟占用很小；只有把“允许偏早”设成不设限、又需要长时间保留时才会变大。长时间保留可改用“按小时分桶的 Redis Hash”（每个桶一个 Hash，字段 = 8 字节指纹），每条可降到约 30～40 字节，代价是检查时要查多个桶。

### 9.5 检查流程

在每个思考签名完整之后（和漂移检测同一位置）：

1. 计算指纹。
2. **原子地“查重并登记”**：Redis 用 `SET key value NX EX <保留秒数>`；内存用加锁的 map。
   - 写入成功 → 第一次出现，通过。
   - 已存在，且记录里的请求 ID ≠ 本请求 → **复用**。
   - 已存在，且是本请求自己的（同一响应里重复出现）→ 也记为复用并标记。
3. 只登记**本次放行**的签名；被拦截尝试的签名也登记（防止上游把同一个坏响应再给下一次重试）。
4. 存储出错（Redis 不可用等）→ 放行并计数、打日志，不影响正常请求。

### 9.6 发现复用后怎么处理

和时间漂移完全一致，复用同一套逻辑：

- 仅观察：标记 ⚠（黄色）+ 飞书。
- 拦截：非流式 429（官方限流文案）并按原有规则重试；流式截断（官方 Overloaded），不重试。
- 日志：`签名拦截`日志的原因写“签名复用”，并记录首次出现的请求 ID、渠道、时间。
- 签名解析弹窗：增加“复用检查”一行：未复用 / 复用（首次出现于请求 X · 渠道 #Y · 时间）。
- 飞书：新增“签名复用”通知，内容 = 请求时间 + 请求 ID + 首次出现的请求 ID/渠道/时间 + 两次相隔多久。

### 9.7 设置项（在“签名时间校验”页加一张卡片）

| 设置 | 默认 | 说明 |
|---|---|---|
| 启用签名复用检测 | 关 | 与时间漂移检测共用“处理方式”“渠道”“模型”范围 |
| 最小保留时长 | 10 分钟 | 实际保留 = max(允许偏早, 这个值) + 余量 |
| 不设限时的保留时长 | 24 小时 | “允许偏早”为不设限时使用 |
| 存储 | 自动 | 有 Redis 用 Redis，否则用内存（多节点时提示） |

---

## 10. 签名真伪校验（官方 count_tokens）— 设计稿，未实现

### 10.1 原理

把上游返回的 thinking 签名放进一个**固定模板对话**，发到官方 `POST https://api.anthropic.com/v1/messages/count_tokens`。该接口免费、不生成内容，但会校验 thinking 块的签名。只替换模板里的 `signature`，不带用户的任何对话内容。

模板（`model` 用本次尝试实际发给上游的模型名；不带 `max_tokens` / `stream` / `temperature` / `metadata`，count_tokens 不接受这些字段）：

```json
{
  "model": "<上游实际模型>",
  "messages": [
    {"role": "user", "content": "Explain quantum entanglement in one paragraph."},
    {"role": "assistant", "content": [
      {"type": "thinking", "thinking": "", "signature": "<待校验签名>"},
      {"type": "text", "text": "<固定回答文本>"}
    ]},
    {"role": "user", "content": "能否用更简单的语言解释？"}
  ]
}
```

请求头：`x-api-key: <官方 Key>`、`anthropic-version: 2023-06-01`、`content-type: application/json`。

### 10.2 判定规则

| 官方返回 | 判定 | 说明 |
|---|---|---|
| 200 | `genuine` 真 | Opus 5 及更早的模型签名不绑定对话，真签名直接通过 |
| 400，错误信息含 `bound to a different conversation` | `genuine` 真 | Fable 5.1/5.2、Opus 5.5、Sonnet 5.5、Haiku 5.5 等模型的签名绑定原对话；放进模板对话会报这个错，说明签名能解开、是真的，只是不属于这段对话 |
| 400，错误信息含 `Invalid \`signature\` in \`thinking\` block`，且**不含** `different conversation` | `forged` 假 | 伪造、篡改或无法解密的签名，唯一的「假」结论 |
| 其他 400（模型不存在、请求格式等）、401/403/429/5xx、超时、熔断中 | `unverified` 未校验 | **一律放行**，只计数；连续失败发飞书告警 |

补充判断（不需要额外请求）：签名头里已解析出的模型（`header_model`，f6）与上游实际模型不一致时，记为 `model_mismatch` 并标黄——不同模型的真签名送到 count_tokens 可能被静默丢弃并返回 200，单看 200 会误判为真。

### 10.3 两种模式

| 模式 | 校验时机 | 结论为假时 |
|---|---|---|
| `notify` 仅提醒 | 签名完整后立即发起，**不阻塞**响应（结论只用于记录和通知，等它只会增加延迟） | 日志标黄 ⚠ + 飞书「签名真伪 · 疑似伪造」，响应照常发给用户 |
| `enforce` 拦截 | 非流式：写回客户端前同步校验；流式：沿用现有「签名事件暂扣到块结束」，在 `content_block_stop` 处同步校验后再放出 | 与时间漂移拦截**完全相同**：非流式按 429 走原有重试规则；流式截断并返回官方 Overloaded，不重试；写 type=8 拦截日志 + 飞书 |

- `unverified` 在两种模式下都放行。
- 同步校验超时默认 3 s，超时按 `unverified`。
- 时间漂移与真伪校验各自出结论，**任一项要求拦截即拦截**；拦截原因分别记录：`early` / `late` / `forged`。
- 同一签名（按指纹）短期缓存结论，避免重复请求。

### 10.4 官方 Key 设置

- 新设置项 `signature_drift_setting.official_api_key`：支持多个 Key（每行一个），轮流使用；某个 Key 返回 401/403 时暂停该 Key 并飞书告警。
- 字段名以 `api_key` 结尾，`controller/option.go` 已有的敏感字段规则会让它**不回传到前端**；另返回 `OfficialApiKeyConfigured` 标记，前端只显示「已配置 N 个」。
- 设置页提供「测试官方 Key」按钮（`POST /api/signature_drift/official_test`，RootAuth）：用一个明显伪造的签名请求一次，期望得到 `forged`，同时验证 Key 可用。
- 可选出站代理 `official_proxy`；请求地址固定为 `https://api.anthropic.com`，不允许配置为任意地址。
- 建议为此单独建一个 workspace，只用于 count_tokens。

### 10.5 设置项（签名时间校验页新增「签名真伪校验」卡片）

| 字段 | 默认值 | 说明 |
|---|---|---|
| ~~`official_verify_enabled`~~ | — | 由第 11 节规则的 `verify_mode` 取代 |
| ~~`official_verify_mode`~~ | — | 同上 |
| `official_api_key` | 空 | 每行一个，只写不读 |
| `official_proxy` | 空 | 可选 |
| `official_timeout_ms` | 3000 | 500～15000 |
| `official_max_concurrency` | 20 | 超出时直接 `unverified`，不排队 |

### 10.6 后端改动点

| 位置 | 改动 |
|---|---|
| `setting/operation_setting/signature_drift_setting.go` | 新字段、默认值、`ValidateSignatureDriftOptions` 校验 |
| 新增 `service/signature_official_verify.go` | 构造模板请求、调用官方接口、按 10.2 分类；Key 轮询、并发上限、熔断、结论缓存 |
| `service/signature_drift.go` `CheckSignatureDrift` | 漂移判定后接入真伪校验并合并结论；`SignatureDriftCheck` 新增 `official_verdict`、`official_status`、`official_latency_ms`、`official_error`（脱敏） |
| `relay/channel/claude/signature_drift.go` | 无结构变化，`Admit` / `checkClaudeResponseSignatures` 通过 `CheckSignatureDrift` 自动获得新校验 |
| `controller/option.go` | `OfficialApiKeyConfigured` 标记 |
| 新路由 | `official_test`（RootAuth） |
| 飞书 | 新标题「签名真伪 · 疑似伪造」「签名真伪 · 已拦截」「官方校验异常」 |

计费不受影响：count_tokens 免费，被拦截的尝试照旧不结算。

### 10.7 前端

- 「签名时间校验」页新增卡片（10.5 的字段 + 测试按钮）。
- 日志详情弹窗「签名校验」区块加一行「官方校验：真 / 假 / 未校验（原因）」。
- ⚠ 标记颜色规则不变：被拦截为红，仅提醒为黄。

### 10.8 上线前实测（P0）

1. 随机改一个字节的签名 → 期望 400 且不含 `different conversation`。
2. 各模型的真签名放进模板 → Opus 5 期望 200；Fable 5.2 / Opus 5.5 / Sonnet 5.5 期望 400 `different conversation` 或 200，二者都判真。
3. Fable 5.2 / Sonnet 5.5 / Haiku 5.5 的签名绑定账号：别的账号的真签名送来时，是否先被丢弃（200）而不是先校验签名——决定这些模型上能否识别伪造。
4. 签名头平台位为 Bedrock / Vertex 的签名送到官方接口的结果，单独归类，不直接判假。
5. 用另一模型的真签名、以上游模型名请求，确认 `model_mismatch` 检查是否必要。

---

## 11. 渠道校验配置（时间校验、真伪校验共用）— 设计稿，未实现

### 11.1 结构：先选渠道，再分客户

一份「渠道配置」= 一组渠道 + 若干客户行：

```
渠道配置「EVE 官渠」  渠道：#140、#193   模型：全部
 ├─ 客户行 1：alice(12)、bob(35)      时间校验：拦截    真伪校验：拦截
 ├─ 客户行 2：tester(99)              时间校验：关闭    真伪校验：关闭
 └─ 其他客户（固定最后一行，不能删）   时间校验：仅提醒  真伪校验：仅提醒
```

- **没有指定客户**时只有一行，显示为「**全部客户**」，它的设置对调用这些渠道的所有用户生效。
- **指定了客户**（加了客户行）后，那一行自动改名为「**其他客户**」，对没被列出的所有用户生效。
- 每一行都单独设置两项：时间校验、真伪校验，各自选 关闭 / 仅提醒 / 拦截。
- 没有出现在任何渠道配置里的渠道：不校验。

这样不再有「客户规则 / 渠道规则」两层概念，一张配置就能看清这个渠道上每类客户怎么处理。

### 11.2 匹配

每次尝试（重试换渠道时重新匹配）：

1. 找包含当前渠道、且模型匹配的渠道配置；没有 → 不校验。
2. 在该配置里找包含当前用户的客户行；找到 → 用该行设置。
3. 找不到 → 用「其他客户 / 全部客户」行。

### 11.3 保存校验（避免混淆，冲突直接拒绝）

- 同一个渠道只能出现在**一份**渠道配置里。配置上的「模型」只是过滤（不在列表里的模型不校验），不能用来把同一渠道拆成多份配置。
- 同一份配置里，一个客户只能出现在**一行**。
- 客户行至少选一个客户；「其他客户 / 全部客户」行始终存在。
- 上限：配置 ≤ 200 份，每份客户行 ≤ 100 行，每行客户 ≤ 1000 个。

### 11.4 与现有设置的关系

- 保留总开关；阈值（允许偏早 / 偏晚、基准时间、读不到时间时的处理）、429 错误文案、官方 Key、代理、超时、并发仍是**全局**设置。
- 现有的「处理方式」「渠道 ID」「模型」退役：已保存旧值且没有任何渠道配置时，自动生成一份配置（渠道 = 旧渠道 ID，模型 = 旧模型，「全部客户」行的时间校验 = 旧处理方式，`observe` → 仅提醒；真伪校验 = 关闭）。旧值留空表示全部渠道的，迁移为「全部 Anthropic 渠道」配置（见 11.5）。
- 第 10 节的真伪校验开关与模式由客户行的「真伪校验」取代。
- 只校验 Anthropic 渠道（type 14）的限制不变。

### 11.5 「全部渠道」

渠道选择里提供一个「全部 Anthropic 渠道」选项，最多一份配置使用它，作为兜底：当前渠道不在任何具体配置中时才用它。保存时它与具体渠道不能混选。

### 11.6 存储

- 单个选项 `signature_drift_setting.channel_policies`，JSON：
  ```json
  [{"id":"p1","name":"EVE 官渠","enabled":true,"channel_ids":[140,193],"all_channels":false,"models":[],
    "customers":[
      {"user_ids":[12,35],"drift_mode":"enforce","verify_mode":"enforce"},
      {"user_ids":[99],"drift_mode":"off","verify_mode":"off"}],
    "others":{"drift_mode":"notify","verify_mode":"notify"}}]
  ```
- 加载后建内存索引 `channelID → policy`、`policy → userID → 行`，匹配 O(1)，不查库。
- 每次校验记录命中的配置名和行（「客户行 1」或「其他客户」），写入日志 admin_info 与飞书。

### 11.7 代码改动点

| 位置 | 改动 |
|---|---|
| `setting/operation_setting/signature_drift_setting.go` | `ChannelPolicies` 字段、旧值迁移、索引、`Resolve(channelID, userID, model)` 取代 `AppliesTo`、保存校验 |
| `service/signature_drift.go` | `SignatureDriftActive` 返回命中行（两项都关闭 = 不启用）；按行的 `drift_mode` / `verify_mode` 决定是否拦截；`SignatureDriftCheck` 新增 `policy_name`、`customer_row`、`drift_mode`、`verify_mode` |
| `relay/channel/claude/signature_drift.go` | 任一项为拦截才暂扣签名事件；都为仅提醒时直接放行、异步校验 |
| 前端设置页 | 见 11.8 |

### 11.8 页面

- 「渠道校验配置」卡片：每份配置一个折叠块，块头显示名称、渠道、模型、启用开关；块内是客户表（客户 / 时间校验 / 真伪校验），最后一行固定为「其他客户」（没有客户行时显示「全部客户」）。
- 「+ 添加客户行」在表格下方；「+ 新增渠道配置」在卡片右上角。
- 「查看命中」：输入用户 + 渠道（+ 模型），显示命中哪份配置的哪一行。
