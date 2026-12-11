package operation_setting

import (
	"fmt"
	"net/url"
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
	// Retained for backward compatibility; superseded by ChannelPolicies when non-empty.
	Mode string `json:"mode"`
	// BaseTime is "attempt_start" or "request_id".
	BaseTime string `json:"base_time"`
	// MaxEarlySeconds and MaxLateSeconds bound the drift on each side; 0 means
	// that side is not limited.
	MaxEarlySeconds     int    `json:"max_early_seconds"`
	MaxLateSeconds      int    `json:"max_late_seconds"`
	DecodeFailureAction string `json:"decode_failure_action"` // pass / flag / block
	// ChannelIds and Models are comma-separated scopes; empty means all.
	// Retained for backward compatibility; superseded by ChannelPolicies when non-empty.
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

	// ChannelPolicies is the channel-first configuration that replaces the legacy
	// Mode/ChannelIds/Models fields. nil (never saved) falls back to those
	// fields; an empty list means no channel is checked.
	ChannelPolicies []ChannelPolicy `json:"channel_policies"`

	// Official verifier settings. OfficialAPIKey is newline-separated API keys
	// and is never returned to the frontend (its option name ends in "api_key").
	OfficialAPIKey    string `json:"official_api_key"`
	OfficialProxy     string `json:"official_proxy"`
	OfficialTimeoutMs int    `json:"official_timeout_ms"`
	// OfficialRetryTimes is how many times a timed-out or failed official
	// request is retried; 1 means one retry after the first failure.
	OfficialRetryTimes int `json:"official_retry_times"`
}

// Policy check modes shared by drift and official verify.
const (
	SignatureDriftPolicyModeOff     = "off"
	SignatureDriftPolicyModeNotify  = "notify"
	SignatureDriftPolicyModeEnforce = "enforce"
)

// PolicyCustomerRow configures one group of users within a ChannelPolicy.
// An empty UserIDs slice is the catch-all row ("all customers" / "other customers").
type PolicyCustomerRow struct {
	UserIDs    []int  `json:"user_ids"`
	DriftMode  string `json:"drift_mode"`
	VerifyMode string `json:"verify_mode"`
}

// ChannelPolicy ties one or more channels (and an optional model filter) to
// customer rows. At most one policy may reference a given channel ID.
type ChannelPolicy struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Enabled     bool                `json:"enabled"`
	ChannelIDs  []int               `json:"channel_ids"`
	AllChannels bool                `json:"all_channels"` // true = all Anthropic channels
	Models      []string            `json:"models"`       // empty = all models
	Customers   []PolicyCustomerRow `json:"customers"`    // specific-user rows
	Others      PolicyCustomerRow   `json:"others"`       // catch-all row
}

// PolicyMatch is the resolved check configuration for one request.
type PolicyMatch struct {
	PolicyName   string
	CustomerDesc string // "全部客户", "其他客户", or "指定客户"
	DriftMode    string // off / notify / enforce
	VerifyMode   string // off / notify / enforce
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

	OfficialTimeoutMs:  5000,
	OfficialRetryTimes: 1,
}

func init() {
	config.GlobalConfig.Register("signature_drift_setting", &signatureDriftSetting)
}

func GetSignatureDriftSetting() *SignatureDriftSetting {
	return &signatureDriftSetting
}

// OfficialAPIKeys returns the configured official API keys, one per line.
func (s *SignatureDriftSetting) OfficialAPIKeys() []string {
	var keys []string
	for line := range strings.SplitSeq(s.OfficialAPIKey, "\n") {
		if key := strings.TrimSpace(line); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

// legacyPolicy converts the retired mode/channel_ids/models fields into the
// single policy they describe, so settings saved before channel policies keep
// working unchanged. The official check stays off for them.
func (s *SignatureDriftSetting) legacyPolicy() ChannelPolicy {
	policy := ChannelPolicy{Name: "legacy", Enabled: true, AllChannels: true}
	for part := range strings.SplitSeq(s.ChannelIds, ",") {
		if id, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && id > 0 {
			policy.ChannelIDs = append(policy.ChannelIDs, id)
		}
	}
	if len(policy.ChannelIDs) > 0 {
		policy.AllChannels = false
	}
	for part := range strings.SplitSeq(s.Models, ",") {
		if name := strings.TrimSpace(part); name != "" {
			policy.Models = append(policy.Models, name)
		}
	}
	driftMode := SignatureDriftPolicyModeNotify
	if s.Mode == SignatureDriftModeEnforce {
		driftMode = SignatureDriftPolicyModeEnforce
	}
	policy.Others = PolicyCustomerRow{DriftMode: driftMode, VerifyMode: SignatureDriftPolicyModeOff}
	return policy
}

func (p *ChannelPolicy) appliesToModel(modelName string) bool {
	return len(p.Models) == 0 || slices.Contains(p.Models, modelName)
}

// Resolve returns the check configuration for a request on channelID by
// userID for modelName. A policy listing the channel wins over the one for all
// Anthropic channels; inside a policy, the row listing the user wins over the
// catch-all row. ok is false when nothing is checked.
func (s *SignatureDriftSetting) Resolve(channelID, userID int, modelName string) (PolicyMatch, bool) {
	if !s.Enabled {
		return PolicyMatch{}, false
	}
	policies := s.ChannelPolicies
	if policies == nil {
		policies = []ChannelPolicy{s.legacyPolicy()}
	}
	var matched *ChannelPolicy
	for i := range policies {
		policy := &policies[i]
		if !policy.Enabled || policy.AllChannels || !slices.Contains(policy.ChannelIDs, channelID) {
			continue
		}
		matched = policy
		break
	}
	if matched == nil {
		for i := range policies {
			if policies[i].Enabled && policies[i].AllChannels {
				matched = &policies[i]
				break
			}
		}
	}
	if matched == nil || !matched.appliesToModel(modelName) {
		return PolicyMatch{}, false
	}
	match := PolicyMatch{PolicyName: matched.Name, CustomerDesc: "all", DriftMode: matched.Others.DriftMode, VerifyMode: matched.Others.VerifyMode}
	if len(matched.Customers) > 0 {
		match.CustomerDesc = "others"
	}
	for i, row := range matched.Customers {
		if slices.Contains(row.UserIDs, userID) {
			match = PolicyMatch{PolicyName: matched.Name, CustomerDesc: fmt.Sprintf("row %d", i+1), DriftMode: row.DriftMode, VerifyMode: row.VerifyMode}
			break
		}
	}
	if match.DriftMode == SignatureDriftPolicyModeOff && match.VerifyMode == SignatureDriftPolicyModeOff {
		return match, false
	}
	return match, true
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
// choice of client error, which is now always the 429, and
// official_max_concurrency to the removed official check limit.
var signatureDriftRetiredOptions = []string{"stream_gate_max_buffer_kb", "stream_gate_max_wait_seconds", "replay_max_ms", "final_error_preset", "official_max_concurrency"}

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
			"final_error_message", "rate_limit_tier", "rate_limit_tokens_per_minute", "rate_limit_org_id",
			"channel_policies", "official_api_key", "official_proxy", "official_timeout_ms", "official_retry_times":
		default:
			return fmt.Errorf("unknown signature drift option: %s", key)
		}
	}
	if value, ok := get("channel_policies"); ok && value != "" && value != "null" {
		var policies []ChannelPolicy
		if err := common.UnmarshalJsonStr(value, &policies); err != nil {
			return fmt.Errorf("%schannel_policies must be a JSON array of channel policies", SignatureDriftOptionPrefix)
		}
		if err := ValidateChannelPolicies(policies); err != nil {
			return err
		}
	}
	if value, ok := get("official_proxy"); ok && value != "" {
		parsed, err := url.Parse(value)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "socks5") || parsed.Host == "" {
			return fmt.Errorf("official proxy must be an http, https or socks5 URL")
		}
	}
	if value, ok := get("official_api_key"); ok && len(value) > 20000 {
		return fmt.Errorf("official API keys are too long")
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
		"max_early_seconds":    {0, 86400},
		"max_late_seconds":     {0, 86400},
		"official_timeout_ms":  {500, 15000},
		"official_retry_times": {0, 5},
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

var policyModes = []string{SignatureDriftPolicyModeOff, SignatureDriftPolicyModeNotify, SignatureDriftPolicyModeEnforce}

// ValidateChannelPolicies rejects configurations where a request could match
// more than one row: a channel in two policies, two all-channel policies, or a
// user in two rows of one policy.
func ValidateChannelPolicies(policies []ChannelPolicy) error {
	if len(policies) > 200 {
		return fmt.Errorf("at most 200 channel policies are allowed")
	}
	channelOwner := map[int]string{}
	allChannelsPolicy := ""
	for i, policy := range policies {
		name := strings.TrimSpace(policy.Name)
		if name == "" {
			name = fmt.Sprintf("#%d", i+1)
		}
		if len([]rune(policy.Name)) > 100 {
			return fmt.Errorf("channel policy %s: name is too long", name)
		}
		if policy.AllChannels {
			if len(policy.ChannelIDs) > 0 {
				return fmt.Errorf("channel policy %s: all Anthropic channels cannot be combined with specific channels", name)
			}
			if allChannelsPolicy != "" {
				return fmt.Errorf("channel policies %s and %s both cover all Anthropic channels", allChannelsPolicy, name)
			}
			allChannelsPolicy = name
		} else if len(policy.ChannelIDs) == 0 {
			return fmt.Errorf("channel policy %s: choose at least one channel", name)
		}
		for _, id := range policy.ChannelIDs {
			if id <= 0 {
				return fmt.Errorf("channel policy %s: invalid channel id %d", name, id)
			}
			if owner, ok := channelOwner[id]; ok {
				return fmt.Errorf("channel #%d is in both channel policies %s and %s", id, owner, name)
			}
			channelOwner[id] = name
		}
		for _, model := range policy.Models {
			if strings.TrimSpace(model) == "" || len(model) > 200 {
				return fmt.Errorf("channel policy %s: invalid model name", name)
			}
		}
		if len(policy.Customers) > 100 {
			return fmt.Errorf("channel policy %s: at most 100 customer rows are allowed", name)
		}
		rows := append([]PolicyCustomerRow{policy.Others}, policy.Customers...)
		for _, row := range rows {
			if !slices.Contains(policyModes, row.DriftMode) || !slices.Contains(policyModes, row.VerifyMode) {
				return fmt.Errorf("channel policy %s: each row needs a time check and an authenticity check mode", name)
			}
		}
		userRow := map[int]int{}
		for r, row := range policy.Customers {
			if len(row.UserIDs) == 0 {
				return fmt.Errorf("channel policy %s: customer row %d has no customers", name, r+1)
			}
			if len(row.UserIDs) > 1000 {
				return fmt.Errorf("channel policy %s: customer row %d has more than 1000 customers", name, r+1)
			}
			for _, userID := range row.UserIDs {
				if userID <= 0 {
					return fmt.Errorf("channel policy %s: invalid user id %d", name, userID)
				}
				if previous, ok := userRow[userID]; ok {
					return fmt.Errorf("channel policy %s: user %d is in both customer rows %d and %d", name, userID, previous, r+1)
				}
				userRow[userID] = r + 1
			}
		}
		if len(policy.Others.UserIDs) > 0 {
			return fmt.Errorf("channel policy %s: the other-customers row cannot list users", name)
		}
	}
	return nil
}
