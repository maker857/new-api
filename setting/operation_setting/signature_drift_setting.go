package operation_setting

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// SignatureDriftSetting controls the thinking-signature time check. Every
// field is editable from the request policy page; these values are defaults.
type SignatureDriftSetting struct {
	Enabled bool `json:"enabled"`
	// Mode is "observe" (flag and notify only) or "enforce" (intercept and retry).
	Mode string `json:"mode"`
	// BaseTime is "attempt_start" or "request_id".
	BaseTime string `json:"base_time"`
	// MaxEarlySeconds and MaxLateSeconds bound the drift on each side; 0 means
	// that side is not limited.
	MaxEarlySeconds     int    `json:"max_early_seconds"`
	MaxLateSeconds      int    `json:"max_late_seconds"`
	DecodeFailureAction string `json:"decode_failure_action"` // pass / flag / block
	// ChannelIds and Models are comma-separated scopes; empty means all.
	ChannelIds string `json:"channel_ids"`
	Models     string `json:"models"`
	// FinalErrorMessage replaces the default text of the 429 a withheld
	// non-stream response fails with; empty quotes Anthropic's own text.
	FinalErrorMessage string `json:"final_error_message"`
	// RateLimitTier picks the column of Anthropic's published input-tokens-per-
	// minute table quoted in the rate-limit message: start, build or scale.
	RateLimitTier string `json:"rate_limit_tier"`
	// RateLimitTokensPerMinute optionally overrides the figure for a model name.
	RateLimitTokensPerMinute string `json:"rate_limit_tokens_per_minute"`
	// RateLimitOrgID is quoted as "org: …"; empty derives one per upstream key.
	RateLimitOrgID string `json:"rate_limit_org_id"`
}

// signatureDriftTierITPM is Anthropic's published Messages API input tokens per
// minute by usage tier (platform.claude.com/docs/en/api/rate-limits). Fable
// models have their own row; every Opus, Sonnet and Haiku row shares one value.
// SignatureDriftTierITPM exposes the table to the settings page.
func SignatureDriftTierITPM() map[string]map[string]int {
	out := map[string]map[string]int{}
	for tier, values := range signatureDriftTierITPM {
		out[tier] = map[string]int{"fable": values.fable, "general": values.general}
	}
	return out
}

var signatureDriftTierITPM = map[string]struct{ fable, general int }{
	"start": {fable: 500000, general: 2000000},
	"build": {fable: 1500000, general: 5000000},
	"scale": {fable: 4000000, general: 10000000},
}

// SignatureDriftRateLimitTemplate reproduces the text of Anthropic's
// per-model input-token rate-limit error. {limit}, {scope}, {model} and {org}
// are filled in; {scope} is "org: <id>, model: <model>" or "model: <model>".
const SignatureDriftRateLimitTemplate = "This request would exceed your organization's rate limit of {limit} input tokens per minute ({scope}). " +
	"For details, refer to: https://platform.claude.com/docs/en/api/rate-limits " +
	"You can see the response headers for current usage. " +
	"Reduce the prompt length or the maximum tokens requested, or try again later. " +
	"View your current limits at https://console.anthropic.com/settings/limits " +
	"You may also contact sales at https://claude.com/contact-sales to discuss your options for a rate limit increase."

// RateLimitTokensPerMinuteFor returns the input-tokens-per-minute figure quoted
// for modelName: an override when set, otherwise the published tier value.
func (s *SignatureDriftSetting) RateLimitTokensPerMinuteFor(modelName string) int {
	limits := map[string]int{}
	if strings.TrimSpace(s.RateLimitTokensPerMinute) != "" {
		_ = common.UnmarshalJsonStr(s.RateLimitTokensPerMinute, &limits)
	}
	if limit, ok := limits[modelName]; ok && limit > 0 {
		return limit
	}
	tier, ok := signatureDriftTierITPM[s.RateLimitTier]
	if !ok {
		tier = signatureDriftTierITPM["build"]
	}
	if strings.Contains(strings.ToLower(modelName), "fable") {
		return tier.fable
	}
	return tier.general
}

// RenderSignatureDriftRateLimitMessage fills the placeholders of template.
func RenderSignatureDriftRateLimitMessage(template, modelName, orgID string, limit int) string {
	var parts []string
	if orgID = strings.TrimSpace(orgID); orgID != "" {
		parts = append(parts, "org: "+orgID)
	}
	if modelName != "" {
		parts = append(parts, "model: "+modelName)
	}
	scope := strings.Join(parts, ", ")
	return strings.NewReplacer(
		"{limit}", formatThousands(limit),
		"{scope}", scope,
		"{model}", modelName,
		"{org}", orgID,
	).Replace(template)
}

func formatThousands(n int) string {
	digits := strconv.Itoa(n)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return b.String()
}

const (
	SignatureDriftModeObserve = "observe"
	SignatureDriftModeEnforce = "enforce"

	SignatureDriftBaseAttemptStart = "attempt_start"
	SignatureDriftBaseRequestID    = "request_id"

	SignatureDriftDecodePass  = "pass"
	SignatureDriftDecodeFlag  = "flag"
	SignatureDriftDecodeBlock = "block"

	SignatureDriftOptionPrefix = "signature_drift_setting."
)

var signatureDriftSetting = SignatureDriftSetting{
	Enabled:             false,
	Mode:                SignatureDriftModeObserve,
	BaseTime:            SignatureDriftBaseAttemptStart,
	MaxEarlySeconds:     120,
	MaxLateSeconds:      120,
	DecodeFailureAction: SignatureDriftDecodePass,

	RateLimitTier:            "build",
	RateLimitTokensPerMinute: "{}",
}

func init() {
	config.GlobalConfig.Register("signature_drift_setting", &signatureDriftSetting)
}

func GetSignatureDriftSetting() *SignatureDriftSetting {
	return &signatureDriftSetting
}

// AppliesTo reports whether the check runs for this channel and model.
func (s *SignatureDriftSetting) AppliesTo(channelID int, modelName string) bool {
	if !s.Enabled {
		return false
	}
	if ids := strings.TrimSpace(s.ChannelIds); ids != "" {
		matched := false
		for part := range strings.SplitSeq(ids, ",") {
			if id, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && id == channelID {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if models := strings.TrimSpace(s.Models); models != "" {
		matched := false
		for part := range strings.SplitSeq(models, ",") {
			if strings.TrimSpace(part) == modelName {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// SignatureDriftRateLimitError is the only error a withheld non-stream
// response fails with: Anthropic's 429 rate_limit_error. newapi retries 429 by
// default, so the ordinary retry rules act on it like on a real upstream 429.
var SignatureDriftRateLimitError = struct {
	Status     int
	ClaudeType string
	OpenAIType string
	OpenAICode string
}{Status: 429, ClaudeType: "rate_limit_error", OpenAIType: "rate_limit_error", OpenAICode: "rate_limit_exceeded"}

// signatureDriftRetiredOptions are no longer used. Values already saved are
// accepted and ignored so the policy keeps loading: the first three belonged
// to the former stream-holding design, final_error_preset to the former
// choice of client error, which is now always the 429.
var signatureDriftRetiredOptions = []string{"stream_gate_max_buffer_kb", "stream_gate_max_wait_seconds", "replay_max_ms", "final_error_preset"}

// signatureDriftForbiddenWords keep the final client error from naming the cause.
var signatureDriftForbiddenWords = []string{"签名", "簽名", "漂移", "signature", "drift", "thinking", "思考"}

// ValidateSignatureDriftOptions checks the signature_drift_setting.* options
// of a whole request-policy snapshot. Missing keys keep their defaults.
func ValidateSignatureDriftOptions(raw map[string]string) error {
	get := func(field string) (string, bool) {
		value, ok := raw[SignatureDriftOptionPrefix+field]
		return strings.TrimSpace(value), ok
	}
	for key := range raw {
		field, ok := strings.CutPrefix(key, SignatureDriftOptionPrefix)
		if !ok {
			continue
		}
		if slices.Contains(signatureDriftRetiredOptions, field) {
			continue
		}
		switch field {
		case "enabled", "mode", "base_time", "max_early_seconds", "max_late_seconds", "decode_failure_action", "channel_ids", "models",
			"final_error_message", "rate_limit_tier", "rate_limit_tokens_per_minute", "rate_limit_org_id":
		default:
			return fmt.Errorf("unknown signature drift option: %s", key)
		}
	}
	if value, ok := get("enabled"); ok {
		if _, err := strconv.ParseBool(value); err != nil {
			return fmt.Errorf("invalid boolean: %senabled", SignatureDriftOptionPrefix)
		}
	}
	enums := map[string][]string{
		"mode":                  {SignatureDriftModeObserve, SignatureDriftModeEnforce},
		"base_time":             {SignatureDriftBaseAttemptStart, SignatureDriftBaseRequestID},
		"decode_failure_action": {SignatureDriftDecodePass, SignatureDriftDecodeFlag, SignatureDriftDecodeBlock},
		"rate_limit_tier":       {"start", "build", "scale"},
	}
	for field, allowed := range enums {
		if value, ok := get(field); ok && !slices.Contains(allowed, value) {
			return fmt.Errorf("invalid value for %s%s", SignatureDriftOptionPrefix, field)
		}
	}
	ranges := map[string][2]int{
		"max_early_seconds": {0, 86400},
		"max_late_seconds":  {0, 86400},
	}
	for field, bounds := range ranges {
		value, ok := get(field)
		if !ok {
			continue
		}
		number, err := strconv.Atoi(value)
		if err != nil || number < bounds[0] || number > bounds[1] {
			return fmt.Errorf("%s%s must be an integer between %d and %d", SignatureDriftOptionPrefix, field, bounds[0], bounds[1])
		}
	}
	if value, ok := get("channel_ids"); ok && value != "" {
		for part := range strings.SplitSeq(value, ",") {
			if id, err := strconv.Atoi(strings.TrimSpace(part)); err != nil || id <= 0 {
				return fmt.Errorf("%schannel_ids must be comma-separated channel ids", SignatureDriftOptionPrefix)
			}
		}
	}
	if value, ok := get("rate_limit_tokens_per_minute"); ok && value != "" {
		limits := map[string]int{}
		if err := common.UnmarshalJsonStr(value, &limits); err != nil {
			return fmt.Errorf("%srate_limit_tokens_per_minute must be a JSON object of model name to tokens per minute", SignatureDriftOptionPrefix)
		}
		for model, limit := range limits {
			if strings.TrimSpace(model) == "" || limit <= 0 || limit > 1000000000 {
				return fmt.Errorf("%srate_limit_tokens_per_minute has an invalid entry for %q", SignatureDriftOptionPrefix, model)
			}
		}
	}
	if value, ok := get("rate_limit_org_id"); ok && len(value) > 100 {
		return fmt.Errorf("%srate_limit_org_id is too long", SignatureDriftOptionPrefix)
	}
	if value, ok := get("final_error_message"); ok {
		if len([]rune(value)) > 1000 {
			return fmt.Errorf("final error message must be at most 1000 characters")
		}
		lower := strings.ToLower(value)
		for _, word := range signatureDriftForbiddenWords {
			if strings.Contains(lower, word) {
				return fmt.Errorf("final error message must not mention the signature check (%s)", word)
			}
		}
	}
	return nil
}
