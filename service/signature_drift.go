package service

import (
	"context"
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
	"github.com/bytedance/gopkg/util/gopool"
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
	// Channel policy that decided how this signature is checked.
	PolicyName  string `json:"policy_name,omitempty"`
	CustomerRow string `json:"customer_row,omitempty"`
	DriftMode   string `json:"drift_mode,omitempty"`
	VerifyMode  string `json:"verify_mode,omitempty"`
	// Official is the count_tokens verdict; nil when that check is off.
	Official *OfficialVerifyResult `json:"official,omitempty"`
}

// pendingOfficialCheck is a notify-mode official check still running; its
// result is folded into checks[index] before the log is written.
type pendingOfficialCheck struct {
	index int
	done  chan OfficialVerifyResult
}

type signatureDriftState struct {
	mu                     sync.Mutex
	checks                 []SignatureDriftCheck
	pending                []pendingOfficialCheck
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

// signatureCheckMatch resolves the channel policy row for the current attempt.
// Only Anthropic channels are checked: other channel types that reuse the
// Claude response handlers (AWS Bedrock, Vertex, Ali, DeepSeek, MiniMax,
// custom) are left alone.
func signatureCheckMatch(c *gin.Context, info *relaycommon.RelayInfo) (operation_setting.PolicyMatch, bool) {
	if c == nil || info == nil {
		return operation_setting.PolicyMatch{}, false
	}
	if common.GetContextKeyInt(c, constant.ContextKeyChannelType) != constant.ChannelTypeAnthropic {
		return operation_setting.PolicyMatch{}, false
	}
	return operation_setting.GetSignatureDriftSetting().Resolve(c.GetInt("channel_id"), c.GetInt("id"), info.OriginModelName)
}

// SignatureDriftActive reports whether signatures of the current attempt are
// checked at all (time check, official check, or both).
func SignatureDriftActive(c *gin.Context, info *relaycommon.RelayInfo) bool {
	_, ok := signatureCheckMatch(c, info)
	return ok
}

// SignatureCheckCanIntercept reports whether either check of the current
// attempt may stop the response, so a stream must hold signature events until
// they are checked. With both checks in notify mode nothing is held.
func SignatureCheckCanIntercept(c *gin.Context, info *relaycommon.RelayInfo) bool {
	match, ok := signatureCheckMatch(c, info)
	return ok && (match.DriftMode == operation_setting.SignatureDriftPolicyModeEnforce || match.VerifyMode == operation_setting.SignatureDriftPolicyModeEnforce)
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
// result. The channel policy row decides which checks run and how: the time
// check compares the issue time with the request; the official check asks
// Anthropic whether the signature is genuine. It reports whether the attempt
// must be stopped: a failed check whose mode is enforce. A failed check in
// notify mode is only flagged; a notify-mode official check runs in the
// background and is folded in before the log is written.
func CheckSignatureDrift(c *gin.Context, info *relaycommon.RelayInfo, signature string, block int, messageID string) (SignatureDriftCheck, bool) {
	setting := operation_setting.GetSignatureDriftSetting()
	match, _ := signatureCheckMatch(c, info)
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
		PolicyName:      match.PolicyName,
		CustomerRow:     match.CustomerDesc,
		DriftMode:       match.DriftMode,
		VerifyMode:      match.VerifyMode,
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

	driftOn := match.DriftMode == operation_setting.SignatureDriftPolicyModeNotify || match.DriftMode == operation_setting.SignatureDriftPolicyModeEnforce
	violation, flag := false, false
	switch {
	case !driftOn:
		if err == nil {
			check.SigTime = header.IssuedAt.Unix()
		}
	case err != nil:
		check.Reason = err.Error()
		switch setting.DecodeFailureAction {
		case operation_setting.SignatureDriftDecodeBlock:
			violation = true
		case operation_setting.SignatureDriftDecodeFlag:
			flag = true
		}
	default:
		check.SigTime = header.IssuedAt.Unix()
		driftRequest := header.IssuedAt.Sub(requestTime).Milliseconds()
		driftAttempt := header.IssuedAt.Sub(attemptTime).Milliseconds()
		check.DriftMsRequestID, check.DriftMsAttempt = &driftRequest, &driftAttempt
		thresholds := sigdrift.Thresholds{MaxEarlySeconds: setting.MaxEarlySeconds, MaxLateSeconds: setting.MaxLateSeconds}
		if exceeded, direction := thresholds.Exceeded(header.IssuedAt, base, now); exceeded {
			violation, check.Reason = true, direction
		}
	}
	intercept := violation && match.DriftMode == operation_setting.SignatureDriftPolicyModeEnforce

	modelName := info.UpstreamModelName
	if modelName == "" {
		modelName = info.OriginModelName
	}
	var pending chan OfficialVerifyResult
	// A time violation that already withholds the attempt needs no official
	// request, so the client does not wait for a verdict it cannot use.
	if !intercept {
		switch match.VerifyMode {
		case operation_setting.SignatureDriftPolicyModeEnforce:
			ctx := context.Background()
			if c.Request != nil {
				ctx = c.Request.Context()
			}
			result := VerifySignatureOfficial(ctx, modelName, signature)
			check.Official = &result
			if result.Verdict == OfficialVerdictForged {
				intercept = true
				if !violation {
					check.Reason = OfficialVerdictForged
				}
			} else if result.Verdict == OfficialVerdictUnverified {
				logger.LogWarn(c, common.LogText("official signature check unverified: %s", result.Detail))
			}
		case operation_setting.SignatureDriftPolicyModeNotify:
			pending = make(chan OfficialVerifyResult, 1)
			gopool.Go(func() {
				pending <- VerifySignatureOfficial(context.Background(), modelName, signature)
			})
		}
	}

	switch {
	case intercept:
		check.Outcome = SignatureDriftIntercepted
	case violation || flag:
		check.Outcome = SignatureDriftFlagged
	case driftOn && err != nil:
		check.Outcome = SignatureDriftDecodeFailed
	default:
		check.Outcome = SignatureDriftPassed
	}

	state := getSignatureDriftState(c, true)
	state.mu.Lock()
	state.checks = append(state.checks, check)
	if pending != nil {
		state.pending = append(state.pending, pendingOfficialCheck{index: len(state.checks) - 1, done: pending})
	}
	switch check.Outcome {
	case SignatureDriftIntercepted:
		state.intercepted++
	case SignatureDriftFlagged:
		state.flagged++
	}
	state.mu.Unlock()

	// A flagged check is reported once. When its official verdict is still
	// running, the report waits for it so one message covers both checks.
	if check.Outcome == SignatureDriftFlagged && pending == nil {
		notifySignatureFlagged(newSignatureAlertSource(c, info.OriginModelName), check)
	}
	return check, intercept
}

// signatureAlertSource is what an alert needs from the request. It is copied
// out of the gin context, which must not be used once the request ends.
type signatureAlertSource struct {
	requestID   string
	channelName string
	modelName   string
}

func newSignatureAlertSource(c *gin.Context, modelName string) signatureAlertSource {
	return signatureAlertSource{requestID: c.GetString(common.RequestIdKey), channelName: c.GetString("channel_name"), modelName: modelName}
}

// notifySignatureFlagged sends the one alert of a check that found a problem
// but let the response through (notify mode).
func notifySignatureFlagged(source signatureAlertSource, check SignatureDriftCheck) {
	if !operation_setting.GetFeishuNotifySetting().NotifyIntercept {
		return
	}
	NotifyFeishu(SignatureDriftFeishuMessage(source.requestID, source.channelName, source.modelName, check,
		signatureAlertTitle(check, "仅提醒"), "仅提醒，响应已正常发给用户"))
}

// signatureTimeProblem is a time check that failed: drift beyond the limit
// or, when configured to count, a signature whose time cannot be read.
func signatureTimeProblem(check SignatureDriftCheck) bool {
	return check.Reason != "" && check.Reason != OfficialVerdictForged
}

func signatureForged(check SignatureDriftCheck) bool {
	return check.Official != nil && check.Official.Verdict == OfficialVerdictForged
}

// signatureAlertTitle names which checks found the problem.
func signatureAlertTitle(check SignatureDriftCheck, action string) string {
	timeProblem, forged := signatureTimeProblem(check), signatureForged(check)
	switch {
	case timeProblem && forged:
		return "【签名时间漂移 + 签名真伪 · " + action + "】"
	case forged:
		return "【签名真伪 · " + action + "】"
	default:
		return "【签名时间漂移 · " + action + "】"
	}
}

// signatureDriftLogTypes are the logs of a request that carry its checks.
var signatureDriftLogTypes = []int{model.LogTypeConsume, model.LogTypeError, model.LogTypeSignatureIntercept}

// finishPendingOfficialChecks waits in the background for the request's
// notify-mode official checks, which never hold the response. Each verdict is
// folded into the recorded checks, a forged one is alerted, and the request's
// logs, written while the checks were running, are updated.
func finishPendingOfficialChecks(source signatureAlertSource, state *signatureDriftState, pending []pendingOfficialCheck, lastAttempt int) {
	wait := OfficialCheckMaxWait() + time.Second
	for _, item := range pending {
		var result OfficialVerifyResult
		select {
		case result = <-item.done:
		case <-time.After(wait):
			result = OfficialVerifyResult{Verdict: OfficialVerdictUnverified, Detail: "no answer in time"}
		}
		state.mu.Lock()
		check := &state.checks[item.index]
		check.Official = &result
		forged := result.Verdict == OfficialVerdictForged
		if forged && check.Outcome == SignatureDriftPassed {
			check.Outcome = SignatureDriftFlagged
			state.flagged++
		}
		if forged && check.Reason == "" {
			check.Reason = OfficialVerdictForged
		}
		snapshot := *check
		state.mu.Unlock()
		if snapshot.Outcome == SignatureDriftFlagged {
			notifySignatureFlagged(source, snapshot)
		}
	}

	state.mu.Lock()
	summary, flag := signatureDriftAdminInfo(state, lastAttempt)
	state.mu.Unlock()
	// The log is written right after the response; retry briefly in case the
	// verdict arrived first.
	for range 5 {
		updated, supported, err := model.UpdateRequestLogOther(source.requestID, signatureDriftLogTypes, func(other string) (string, bool) {
			return patchSignatureDriftLogOther(other, summary, flag)
		})
		if err != nil {
			common.SysError(common.LogText("failed to update signature check log: %s", err.Error()))
			return
		}
		if !supported || updated > 0 {
			return
		}
		time.Sleep(time.Second)
	}
}

// patchSignatureDriftLogOther replaces the checks and the marker in a stored
// log. A withheld attempt's own log keeps its marker.
func patchSignatureDriftLogOther(other string, summary map[string]any, flag string) (string, bool) {
	stored := map[string]any{}
	if other != "" {
		if err := common.UnmarshalJsonStr(other, &stored); err != nil {
			return "", false
		}
	}
	adminInfo, _ := stored["admin_info"].(map[string]any)
	if adminInfo == nil {
		adminInfo = map[string]any{}
	}
	adminInfo["signature_drift"] = summary
	if adminInfo[model.SignatureDriftFlagKey] != "intercept_attempt" {
		if flag == "" {
			delete(adminInfo, model.SignatureDriftFlagKey)
		} else {
			adminInfo[model.SignatureDriftFlagKey] = flag
		}
	}
	stored["admin_info"] = adminInfo
	data, err := common.Marshal(stored)
	if err != nil {
		return "", false
	}
	return string(data), true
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
		title := signatureAlertTitle(check, "已拦截")
		modelName := ""
		if relayInfo != nil {
			modelName = relayInfo.OriginModelName
		}
		NotifyFeishu(SignatureDriftFeishuMessage(c.GetString(common.RequestIdKey), c.GetString("channel_name"), modelName, check, title, handling))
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
	return clientErr
}

// SignatureDriftFeishuSample renders an intercept alert with sample values so
// the settings test button shows what each kind of intercept actually sends.
func SignatureDriftFeishuSample(official bool) FeishuMessage {
	now := time.Now()
	drift := int64(-300_000)
	check := SignatureDriftCheck{
		Attempt:          1,
		ChannelID:        1,
		RequestTime:      now.UnixMilli(),
		AttemptTime:      now.UnixMilli(),
		DriftMsRequestID: &drift,
		DriftMsAttempt:   &drift,
		SigTime:          now.Add(-5 * time.Minute).Unix(),
		BaseTime:         "attempt_start",
		MaxEarlySeconds:  120,
		MaxLateSeconds:   120,
		Reason:           "early",
		PolicyName:       "示例规则",
		CustomerRow:      "其他客户",
		DriftMode:        "enforce",
		VerifyMode:       "off",
	}
	if official {
		check.Reason = OfficialVerdictForged
		check.DriftMode, check.VerifyMode = "off", "enforce"
		check.Official = &OfficialVerifyResult{Verdict: OfficialVerdictForged, Status: http.StatusBadRequest, LatencyMs: 620,
			Detail: "invalid_request_error: messages.1.content.0: Invalid `signature` in `thinking` block"}
	}
	message := SignatureDriftFeishuMessage("req_sample_0123456789", "mock-upstream", "claude-opus-4-8", check,
		signatureAlertTitle(check, "已拦截"), "已拦截，按请求策略重试")
	message.Lines = append([]string{"这是一条测试消息，以下为示例数据。"}, message.Lines...)
	return message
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
	// Notify-mode official checks still running are not waited for: the log
	// shows them as pending and is updated when they finish.
	pending := state.pending
	state.pending = nil
	for _, item := range pending {
		if state.checks[item.index].Official == nil {
			state.checks[item.index].Official = &OfficialVerifyResult{Verdict: OfficialVerdictPending}
		}
	}
	if len(state.checks) == 0 {
		state.mu.Unlock()
		return
	}
	summary, flag := signatureDriftAdminInfo(state, lastAttempt)
	state.mu.Unlock()
	other.SetAdmin("signature_drift", summary)
	if flag != "" {
		other.SetAdmin(model.SignatureDriftFlagKey, flag)
	}
	if len(pending) > 0 {
		source := newSignatureAlertSource(c, c.GetString("original_model"))
		gopool.Go(func() { finishPendingOfficialChecks(source, state, pending, lastAttempt) })
	}
}

// signatureDriftAdminInfo builds the checks shown in a log and the marker of
// the attempt the log reports on. The caller holds state.mu.
func signatureDriftAdminInfo(state *signatureDriftState, lastAttempt int) (map[string]any, string) {
	summary := map[string]any{
		"intercepted": state.intercepted,
		"flagged":     state.flagged,
		"checks":      append([]SignatureDriftCheck(nil), state.checks...),
	}
	intercepted, flagged, unverified := false, false, false
	for _, check := range state.checks {
		if check.Attempt != lastAttempt {
			continue
		}
		intercepted = intercepted || check.Outcome == SignatureDriftIntercepted
		flagged = flagged || check.Outcome == SignatureDriftFlagged
		unverified = unverified || check.Official != nil && check.Official.Verdict == OfficialVerdictUnverified
	}
	switch {
	case intercepted:
		return summary, "intercepted"
	case flagged:
		return summary, "flagged"
	case unverified:
		// The response was let through, but the authenticity check could not
		// conclude (timeout, unreachable proxy, rejected key).
		return summary, "unverified"
	}
	return summary, ""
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

// SignatureDriftFeishuMessage renders one intercept alert. It takes the values
// it needs instead of a request context so the settings test button can render
// a sample of the same message.
func SignatureDriftFeishuMessage(requestID, channelName, modelName string, check SignatureDriftCheck, title, handling string) FeishuMessage {
	lines := []string{
		"请求时间(newapi)：" + formatGatewayTime(time.UnixMilli(check.RequestTime)),
		"请求 ID：" + requestID,
	}
	if signatureTimeProblem(check) {
		direction := map[string]string{"early": "签名早于基准时间", "late": "签名晚于校验时间"}[check.Reason]
		lines = append(lines,
			"漂移偏差："+formatDriftSeconds(check.DriftMsRequestID)+"（相对请求 ID 时间）",
			"本次尝试漂移："+formatDriftSeconds(check.DriftMsAttempt),
			fmt.Sprintf("阈值：早 %d s / 晚 %d s（基准：%s）", check.MaxEarlySeconds, check.MaxLateSeconds, check.BaseTime),
		)
		if direction != "" {
			lines = append(lines, "方向："+direction)
		} else if check.Reason != "" {
			lines = append(lines, "原因："+check.Reason)
		}
		if check.SigTime > 0 {
			lines = append(lines, "签名时间："+formatGatewayTime(time.Unix(check.SigTime, 0)))
		}
	}
	if signatureForged(check) {
		official := check.Official
		lines = append(lines,
			"真伪：官方校验判定签名无效（伪造或被篡改）",
			fmt.Sprintf("官方响应：HTTP %d，耗时 %d ms", official.Status, official.LatencyMs),
		)
		if official.Detail != "" {
			lines = append(lines, "官方说明："+official.Detail)
		}
	}
	lines = append(lines,
		fmt.Sprintf("渠道：#%d %s ｜ 模型：%s ｜ 第 %d 次尝试", check.ChannelID, channelName, modelName, check.Attempt),
		fmt.Sprintf("规则：%s / %s（时间校验：%s，真伪校验：%s）", check.PolicyName, check.CustomerRow, check.DriftMode, check.VerifyMode),
		"处理："+handling,
	)
	return FeishuMessage{Title: title, Lines: lines}
}
