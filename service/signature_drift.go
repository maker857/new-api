package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/sigdrift"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

const signatureDriftContextKey = "signature_drift_state"

// Signature check outcomes.
const (
	SignatureDriftPassed       = "passed"
	SignatureDriftIntercepted  = "intercepted"
	SignatureDriftFlagged      = "flagged"
	SignatureDriftDecodeFailed = "decode_failed"
)

// SignatureDriftCheck is one checked signature. It is written only under
// admin_info, so the identity and fingerprint never reach the request owner.
type SignatureDriftCheck struct {
	Attempt          int    `json:"attempt"`
	ChannelID        int    `json:"channel_id"`
	Block            int    `json:"block"`
	Outcome          string `json:"outcome"`
	Reason           string `json:"reason,omitempty"`
	SigTime          int64  `json:"sig_time,omitempty"`
	RequestTime      int64  `json:"request_time_ms"`
	AttemptTime      int64  `json:"attempt_time_ms"`
	CheckedAt        int64  `json:"checked_at_ms"`
	DriftMsRequestID *int64 `json:"drift_ms_request_id,omitempty"`
	DriftMsAttempt   *int64 `json:"drift_ms_attempt,omitempty"`
	BaseTime         string `json:"base_time"`
	MaxEarlySeconds  int    `json:"max_early_seconds"`
	MaxLateSeconds   int    `json:"max_late_seconds"`
	// Decoded signature header, as the probe script reports it.
	HeaderVersion  *uint64 `json:"header_version,omitempty"`
	Platform       *int    `json:"platform,omitempty"`
	HeaderModel    string  `json:"header_model,omitempty"`
	Marker         string  `json:"marker,omitempty"`
	Identity       string  `json:"identity,omitempty"`
	SignatureBytes int     `json:"signature_length"`
	Fingerprint    string  `json:"fingerprint"`
	MessageID      string  `json:"upstream_message_id,omitempty"`
}

type signatureDriftState struct {
	mu                     sync.Mutex
	checks                 []SignatureDriftCheck
	intercepted            int
	flagged                int
	lastAttemptIntercepted bool
	withheldUsage          *dto.Usage
	withheldEstimated      bool
	withheldMessageID      string
	withheldDelivered      bool
	lastAttemptDelivered   bool
}

func getSignatureDriftState(c *gin.Context, create bool) *signatureDriftState {
	if c == nil {
		return nil
	}
	if value, ok := c.Get(signatureDriftContextKey); ok {
		return value.(*signatureDriftState)
	}
	if !create {
		return nil
	}
	state := &signatureDriftState{}
	c.Set(signatureDriftContextKey, state)
	return state
}

// SignatureDriftActive reports whether signatures of the current attempt are
// checked. Only Anthropic channels are checked: other channel types that reuse
// the Claude response handlers (AWS Bedrock, Vertex, Ali, DeepSeek, MiniMax,
// custom) are left alone.
func SignatureDriftActive(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if c == nil || info == nil {
		return false
	}
	if common.GetContextKeyInt(c, constant.ContextKeyChannelType) != constant.ChannelTypeAnthropic {
		return false
	}
	return operation_setting.GetSignatureDriftSetting().AppliesTo(c.GetInt("channel_id"), info.OriginModelName)
}

func signatureFingerprint(signature string) string {
	sum := sha256.Sum256([]byte(signature))
	head, tail := signature, ""
	if len(signature) > 16 {
		head, tail = signature[:8], signature[len(signature)-8:]
	}
	return fmt.Sprintf("%s…%s/len=%d/sha=%s", head, tail, len(signature), hex.EncodeToString(sum[:6]))
}

func signatureDriftBaseTimes(c *gin.Context, info *relaycommon.RelayInfo) (requestTime, attemptTime time.Time) {
	requestTime, ok := sigdrift.RequestIDTime(c.GetString(common.RequestIdKey))
	if !ok {
		requestTime = info.StartTime
	}
	attemptTime = RequestPolicy(c).AttemptStartedAt
	if attemptTime.IsZero() {
		attemptTime = requestTime
	}
	return requestTime, attemptTime
}

// CheckSignatureDrift checks one complete thinking signature and records the
// result. It reports whether the attempt must be stopped: a violation in
// intercept mode. In observe mode a violation is only flagged.
func CheckSignatureDrift(c *gin.Context, info *relaycommon.RelayInfo, signature string, block int, messageID string) (SignatureDriftCheck, bool) {
	setting := operation_setting.GetSignatureDriftSetting()
	now := time.Now()
	requestTime, attemptTime := signatureDriftBaseTimes(c, info)
	base := attemptTime
	if setting.BaseTime == operation_setting.SignatureDriftBaseRequestID {
		base = requestTime
	}
	check := SignatureDriftCheck{
		Attempt:         RequestPolicy(c).Attempts,
		ChannelID:       c.GetInt("channel_id"),
		Block:           block,
		RequestTime:     requestTime.UnixMilli(),
		AttemptTime:     attemptTime.UnixMilli(),
		CheckedAt:       now.UnixMilli(),
		BaseTime:        setting.BaseTime,
		MaxEarlySeconds: setting.MaxEarlySeconds,
		MaxLateSeconds:  setting.MaxLateSeconds,
		Fingerprint:     signatureFingerprint(signature),
		MessageID:       messageID,
	}
	header, err := sigdrift.Decode(signature)
	check.SignatureBytes = len(signature)
	if header.Version != 0 {
		version := header.Version
		check.HeaderVersion = &version
	}
	check.HeaderModel, check.Marker = header.Model, header.Marker
	if header.HasPlatform {
		platform := int(header.Platform)
		check.Platform = &platform
	}
	check.Identity = header.Identity

	violation, flag := false, false
	if err != nil {
		check.Reason = err.Error()
		switch setting.DecodeFailureAction {
		case operation_setting.SignatureDriftDecodeBlock:
			violation = true
		case operation_setting.SignatureDriftDecodeFlag:
			flag = true
		}
	} else {
		check.SigTime = header.IssuedAt.Unix()
		driftRequest := header.IssuedAt.Sub(requestTime).Milliseconds()
		driftAttempt := header.IssuedAt.Sub(attemptTime).Milliseconds()
		check.DriftMsRequestID, check.DriftMsAttempt = &driftRequest, &driftAttempt
		thresholds := sigdrift.Thresholds{MaxEarlySeconds: setting.MaxEarlySeconds, MaxLateSeconds: setting.MaxLateSeconds}
		if exceeded, direction := thresholds.Exceeded(header.IssuedAt, base, now); exceeded {
			violation, check.Reason = true, direction
		}
	}
	intercept := violation && setting.Mode == operation_setting.SignatureDriftModeEnforce
	switch {
	case intercept:
		check.Outcome = SignatureDriftIntercepted
	case violation || flag:
		check.Outcome = SignatureDriftFlagged
	case err != nil:
		check.Outcome = SignatureDriftDecodeFailed
	default:
		check.Outcome = SignatureDriftPassed
	}

	state := getSignatureDriftState(c, true)
	state.mu.Lock()
	state.checks = append(state.checks, check)
	switch check.Outcome {
	case SignatureDriftIntercepted:
		state.intercepted++
	case SignatureDriftFlagged:
		state.flagged++
	}
	state.mu.Unlock()

	if check.Outcome == SignatureDriftFlagged && operation_setting.GetFeishuNotifySetting().NotifyReleased {
		NotifyFeishu(signatureDriftFeishuMessage(c, info, check, "【签名时间漂移 · 已标记】", "超出阈值，仅观察模式，响应已正常发给用户"))
	}
	return check, intercept
}

// NoteSignatureDriftWithheld keeps the usage of the attempt being stopped so
// the intercept log can show what it would have cost. estimated is true when
// the output tokens were estimated because upstream never reported them.
// delivered is true when part of a stream had already reached the client
// before it was cut off.
func NoteSignatureDriftWithheld(c *gin.Context, usage *dto.Usage, estimated bool, messageID string, delivered bool) {
	state := getSignatureDriftState(c, true)
	state.mu.Lock()
	defer state.mu.Unlock()
	if usage != nil {
		cloned := *usage
		state.withheldUsage = &cloned
	}
	state.withheldEstimated = estimated
	state.withheldMessageID = messageID
	state.withheldDelivered = delivered
}

// NewSignatureDriftError is the error of a stopped attempt. A withheld attempt
// carries status 429, so the ordinary retry rules decide on it exactly as on an
// upstream 429. A stream already partly sent carries 200, the status its client
// received before the error event, and is never retried: the retry would
// append a second answer to it. The internal code routes logging and is
// replaced before anything reaches the client.
func NewSignatureDriftError(check SignatureDriftCheck, delivered bool) *types.NewAPIError {
	detail := check.Reason
	if check.DriftMsRequestID != nil {
		detail = fmt.Sprintf("%s, drift %.1fs from request id", check.Reason, float64(*check.DriftMsRequestID)/1000)
	}
	status := operation_setting.SignatureDriftRateLimitError.Status
	options := []types.NewAPIErrorOptions{types.ErrOptionWithNoRecordErrorLog()}
	if delivered {
		status = http.StatusOK
		options = append(options, types.ErrOptionWithSkipRetry())
	}
	return types.NewErrorWithStatusCode(errors.New("thinking signature time drift: "+detail), types.ErrorCodeSignatureTimeDrift, status, options...)
}

func IsSignatureDriftError(err *types.NewAPIError) bool {
	return err != nil && err.GetErrorCode() == types.ErrorCodeSignatureTimeDrift
}

// estimateWithheldQuota prices the withheld attempt for display only. It runs
// the settlement calculation without consuming anything and restores the
// saturation marker it may set, so the real settlement stays unaffected.
func estimateWithheldQuota(c *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage) int {
	if relayInfo == nil || usage == nil {
		return 0
	}
	savedClamp := relayInfo.QuotaClamp
	defer func() { relayInfo.QuotaClamp = savedClamp }()
	billingUsage := effectiveBillingUsage(usage)
	summary := calculateTextQuotaSummary(c, relayInfo, billingUsage)
	quota := summary.Quota
	if snap := relayInfo.TieredBillingSnapshot; snap != nil && billingUsage != nil {
		used := billingexpr.UsedVarsByHash(snap.ExprString, snap.ExprHash)
		params := BuildTieredTokenParams(billingUsage, summary.IsClaudeUsageSemantic, used)
		if ok, tieredQuota, result := TryTieredSettle(relayInfo, params); ok {
			quota = composeTieredTextQuota(relayInfo, summary, tieredQuota, result)
		}
	}
	return max(quota, 0)
}

// RecordSignatureDriftAttempt writes the admin-only log of a withheld attempt
// and sends the intercept alert. final is true when no retry follows.
func RecordSignatureDriftAttempt(c *gin.Context, channelID int, relayInfo *relaycommon.RelayInfo, final bool) {
	state := getSignatureDriftState(c, true)
	state.mu.Lock()
	var check SignatureDriftCheck
	for i := len(state.checks) - 1; i >= 0; i-- {
		if state.checks[i].Outcome == SignatureDriftIntercepted {
			check = state.checks[i]
			break
		}
	}
	usage, estimated, delivered := state.withheldUsage, state.withheldEstimated, state.withheldDelivered
	state.withheldUsage, state.withheldEstimated, state.withheldMessageID, state.withheldDelivered = nil, false, "", false
	state.lastAttemptDelivered = delivered
	state.lastAttemptIntercepted = true
	state.mu.Unlock()

	wouldBeQuota := estimateWithheldQuota(c, relayInfo, usage)
	other := model.NewLogOther()
	AppendRelayLogAdminInfo(c, relayInfo, other)
	detail := map[string]any{"check": check, "would_be_quota": wouldBeQuota, "final": final, "stream_truncated": delivered}
	promptTokens, completionTokens := 0, 0
	if usage != nil {
		promptTokens, completionTokens = usage.PromptTokens, usage.CompletionTokens
		detail["upstream_usage"] = map[string]any{
			"prompt_tokens":         usage.PromptTokens,
			"completion_tokens":     usage.CompletionTokens,
			"cache_read_tokens":     usage.PromptTokensDetails.CachedTokens,
			"cache_creation_tokens": usage.PromptTokensDetails.CachedCreationTokens,
			"completion_estimated":  estimated,
		}
	}
	other.SetAdmin("signature_intercept", detail)
	other.SetAdmin(model.SignatureDriftFlagKey, "intercept_attempt")
	startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
	if startTime.IsZero() {
		startTime = time.Now()
	}
	// The row shows what the client received, never the reason it was withheld.
	clientErr := SignatureDriftStreamError()
	if !delivered {
		format := types.RelayFormatOpenAI
		if relayInfo != nil {
			format = relayInfo.RelayFormat
		}
		clientErr = SignatureDriftClientError(c, relayInfo, format)
	}
	model.RecordSignatureInterceptLog(c, c.GetInt("id"), model.RecordSignatureInterceptLogParams{
		ChannelId:        channelID,
		Content:          clientErr.MaskSensitiveErrorWithStatusCode(),
		ModelName:        c.GetString("original_model"),
		TokenName:        c.GetString("token_name"),
		TokenId:          c.GetInt("token_id"),
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		UseTimeSeconds:   int(time.Since(startTime).Seconds()),
		IsStream:         common.GetContextKeyBool(c, constant.ContextKeyIsStream),
		Group:            c.GetString("group"),
		Other:            other,
	})
	logger.LogWarn(c, common.LogText("signature time drift: attempt %d on channel #%d withheld (%s)", check.Attempt, channelID, check.Reason))
	if operation_setting.GetFeishuNotifySetting().NotifyIntercept {
		handling := "已拦截，按请求策略重试"
		switch {
		case delivered:
			handling = "流式输出已截断并返回错误，不重试"
		case final:
			handling = "已拦截，不再重试"
		}
		NotifyFeishu(signatureDriftFeishuMessage(c, relayInfo, check, "【签名时间漂移 · 拦截】", handling))
	}
}

// NoteSignatureDriftOtherFailure clears the withheld marker when a later
// attempt fails for another reason, so that failure is reported as itself.
func NoteSignatureDriftOtherFailure(c *gin.Context) {
	if state := getSignatureDriftState(c, false); state != nil {
		state.mu.Lock()
		state.lastAttemptIntercepted = false
		state.mu.Unlock()
	}
}

// FinishSignatureDrift runs after routing stops. When the request failed and
// its last attempt was withheld, it writes the user-visible error log with the
// configured generic message, sends the final-failure alert, and returns the
// fixed client error in place of the internal one.
func FinishSignatureDrift(c *gin.Context, relayInfo *relaycommon.RelayInfo, format types.RelayFormat, apiErr *types.NewAPIError) *types.NewAPIError {
	state := getSignatureDriftState(c, false)
	if state == nil || apiErr == nil {
		return apiErr
	}
	state.mu.Lock()
	lastIntercepted, intercepted := state.lastAttemptIntercepted, state.intercepted
	checks := append([]SignatureDriftCheck(nil), state.checks...)
	state.mu.Unlock()
	if !lastIntercepted || intercepted == 0 {
		return apiErr
	}

	clientErr := SignatureDriftClientError(c, relayInfo, format)
	if state.lastAttemptDelivered {
		clientErr = SignatureDriftStreamError()
	}
	if constant.ErrorLogEnabled {
		other := model.NewLogOther()
		if c.Request != nil && c.Request.URL != nil {
			other.SetPublic("request_path", c.Request.URL.Path)
		}
		other.SetPublic("status_code", clientErr.StatusCode)
		AppendRelayLogAdminInfo(c, relayInfo, other)
		startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startTime.IsZero() {
			startTime = time.Now()
		}
		model.RecordErrorLog(c, c.GetInt("id"), c.GetInt("channel_id"), c.GetString("original_model"), c.GetString("token_name"),
			clientErr.MaskSensitiveErrorWithStatusCode(), c.GetInt("token_id"), int(time.Since(startTime).Seconds()), common.GetContextKeyBool(c, constant.ContextKeyIsStream), c.GetString("group"), other)
	}
	if operation_setting.GetFeishuNotifySetting().NotifyFinalFailure {
		NotifyFeishu(signatureDriftFinalFeishuMessage(c, relayInfo, checks, apiErr))
	}
	return clientErr
}

// SignatureDriftStreamError ends a stream cut off mid-way. It is exactly the
// mid-stream error Anthropic documents (event: error, overloaded_error,
// "Overloaded") and the one newapi already relays when an Anthropic upstream
// overloads mid-stream, so clients treat it as an ordinary interrupted stream.
// Its status is the 200 the client's response had already started with.
func SignatureDriftStreamError() *types.NewAPIError {
	return types.WithClaudeError(types.ClaudeError{Type: "overloaded_error", Message: "Overloaded"}, http.StatusOK,
		types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
}

// signatureDriftOrgID derives an organization ID in Anthropic's format (a
// lowercase version-4 UUID) from the upstream key. Each key, like each real
// account, always shows the same ID; the hash does not reveal the key.
func signatureDriftOrgID(channelKey string) string {
	sum := sha256.Sum256([]byte("new-api/signature-drift/org/" + channelKey))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// signatureDriftModelPattern is the shape of an Anthropic model id, dated or
// not (claude-sonnet-4-6, claude-sonnet-4-5-20250929).
var signatureDriftModelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,99}$`)

// signatureDriftQuotedModel is the model named in the rate-limit text: the one
// actually sent upstream, as Anthropic would quote it, else the one the client
// asked for. A name that does not look like a model id is never quoted.
func signatureDriftQuotedModel(c *gin.Context, relayInfo *relaycommon.RelayInfo) string {
	candidates := []string{c.GetString("original_model")}
	if relayInfo != nil {
		candidates = []string{relayInfo.UpstreamModelName, relayInfo.OriginModelName, c.GetString("original_model")}
	}
	for _, name := range candidates {
		if name = strings.TrimSpace(name); signatureDriftModelPattern.MatchString(name) {
			return name
		}
	}
	return ""
}

// SignatureDriftClientError builds the fixed error the client receives. It
// carries only the preset status, type, code and message plus the request id,
// with the same headers as any other error newapi returns.
func SignatureDriftClientError(c *gin.Context, relayInfo *relaycommon.RelayInfo, format types.RelayFormat) *types.NewAPIError {
	setting := operation_setting.GetSignatureDriftSetting()
	// The default is Anthropic's own per-model rate-limit text.
	message := strings.TrimSpace(setting.FinalErrorMessage)
	if message == "" {
		message = operation_setting.SignatureDriftRateLimitTemplate
	}
	modelName := signatureDriftQuotedModel(c, relayInfo)
	orgID := strings.TrimSpace(setting.RateLimitOrgID)
	if orgID == "" {
		orgID = signatureDriftOrgID(common.GetContextKeyString(c, constant.ContextKeyChannelKey))
	}
	message = operation_setting.RenderSignatureDriftRateLimitMessage(message, modelName, orgID,
		setting.RateLimitTokensPerMinuteFor(modelName))
	// The relay error handler appends the request id only to the internal error
	// text; OpenAI- and Claude-typed bodies return their own message, so the id
	// is included here.
	message = common.MessageWithRequestId(message, c.GetString(common.RequestIdKey))
	rateLimit := operation_setting.SignatureDriftRateLimitError
	if format == types.RelayFormatClaude {
		return types.WithClaudeError(types.ClaudeError{Type: rateLimit.ClaudeType, Message: message}, rateLimit.Status,
			types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return types.WithOpenAIError(types.OpenAIError{Type: rateLimit.OpenAIType, Code: rateLimit.OpenAICode, Message: message}, rateLimit.Status,
		types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
}

// AppendSignatureDriftAdminInfo adds the request's signature checks to a log
// under admin_info and sets the marker the log filter and the console use.
// The marker follows the attempt the log reports on, the last one: a request
// answered after a withheld attempt is unmarked, because that attempt has an
// intercept log of its own. The check history stays for the details popup.
func AppendSignatureDriftAdminInfo(c *gin.Context, other *model.LogOther) {
	state := getSignatureDriftState(c, false)
	if state == nil || other == nil {
		return
	}
	lastAttempt := RequestPolicy(c).Attempts
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.checks) == 0 {
		return
	}
	other.SetAdmin("signature_drift", map[string]any{
		"intercepted": state.intercepted,
		"flagged":     state.flagged,
		"checks":      state.checks,
	})
	intercepted, flagged := false, false
	for _, check := range state.checks {
		if check.Attempt != lastAttempt {
			continue
		}
		intercepted = intercepted || check.Outcome == SignatureDriftIntercepted
		flagged = flagged || check.Outcome == SignatureDriftFlagged
	}
	switch {
	case intercepted:
		other.SetAdmin(model.SignatureDriftFlagKey, "intercepted")
	case flagged:
		other.SetAdmin(model.SignatureDriftFlagKey, "flagged")
	}
}

func formatGatewayTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04:05.000 (MST -07:00)")
}

func formatDriftSeconds(ms *int64) string {
	if ms == nil {
		return "无法解析"
	}
	return fmt.Sprintf("%+.1f s", float64(*ms)/1000)
}

func signatureDriftFeishuMessage(c *gin.Context, info *relaycommon.RelayInfo, check SignatureDriftCheck, title, handling string) FeishuMessage {
	requestTime := time.UnixMilli(check.RequestTime)
	modelName := ""
	if info != nil {
		modelName = info.OriginModelName
	}
	direction := map[string]string{"early": "签名早于基准时间", "late": "签名晚于校验时间"}[check.Reason]
	lines := []string{
		"请求时间(newapi)：" + formatGatewayTime(requestTime),
		"请求 ID：" + c.GetString(common.RequestIdKey),
		"漂移偏差：" + formatDriftSeconds(check.DriftMsRequestID) + "（相对请求 ID 时间）",
		"本次尝试漂移：" + formatDriftSeconds(check.DriftMsAttempt),
		fmt.Sprintf("阈值：早 %d s / 晚 %d s（基准：%s）", check.MaxEarlySeconds, check.MaxLateSeconds, check.BaseTime),
	}
	if direction != "" {
		lines = append(lines, "方向："+direction)
	} else if check.Reason != "" {
		lines = append(lines, "原因："+check.Reason)
	}
	if check.SigTime > 0 {
		lines = append(lines, "签名时间："+formatGatewayTime(time.Unix(check.SigTime, 0)))
	}
	lines = append(lines,
		fmt.Sprintf("渠道：#%d %s ｜ 模型：%s ｜ 第 %d 次尝试", check.ChannelID, c.GetString("channel_name"), modelName, check.Attempt),
		"处理："+handling,
	)
	return FeishuMessage{Title: title, Lines: lines}
}

func signatureDriftFinalFeishuMessage(c *gin.Context, info *relaycommon.RelayInfo, checks []SignatureDriftCheck, apiErr *types.NewAPIError) FeishuMessage {
	requestTime, _ := signatureDriftBaseTimes(c, info)
	reason := "重试次数已用完"
	state := getSignatureDriftState(c, false)
	if state != nil && state.lastAttemptDelivered {
		reason = "流式输出已截断，不重试"
	} else if !IsSignatureDriftError(apiErr) {
		reason = "最后一次重试未能选到可用渠道：" + apiErr.Error()
	} else if events := RequestPolicy(c).Events(); len(events) > 0 {
		switch events[len(events)-1].Decision.Reason {
		case "status_not_retryable", "system_retry_exclusion":
			reason = "该状态码不在自动重试规则内"
		case "strict_session":
			reason = "会话严格模式不允许重试"
		case "pinned_channel":
			reason = "请求固定了渠道，不允许重试"
		}
	}
	lines := []string{
		"请求时间(newapi)：" + formatGatewayTime(requestTime),
		"请求 ID：" + c.GetString(common.RequestIdKey),
		"失败原因：" + reason,
	}
	for _, check := range checks {
		if check.Outcome != SignatureDriftIntercepted {
			continue
		}
		lines = append(lines, fmt.Sprintf("第 %d 次尝试：渠道 #%d，漂移 %s", check.Attempt, check.ChannelID, formatDriftSeconds(check.DriftMsRequestID)))
	}
	if info != nil {
		lines = append(lines, "模型："+info.OriginModelName)
	}
	return FeishuMessage{Title: "【签名时间漂移 · 最终失败】", Lines: lines}
}
