package operation_setting

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
)

// FeishuNotifySetting configures the Feishu (Lark) custom bot used for
// administrator alerts. The webhook URL carries the bot token, so its option
// key ends in "secret" and the generic option list never returns it.
type FeishuNotifySetting struct {
	Enabled            bool   `json:"enabled"`
	WebhookSecret      string `json:"webhook_secret"`
	SignSecret         string `json:"sign_secret"`
	NotifyIntercept    bool   `json:"notify_intercept"`
	NotifyFinalFailure bool   `json:"notify_final_failure"`
	NotifyReleased     bool   `json:"notify_released"`
	RateLimitPerMinute int    `json:"rate_limit_per_minute"`
}

const FeishuNotifyOptionPrefix = "feishu_notify_setting."

var feishuNotifySetting = FeishuNotifySetting{
	NotifyIntercept:    true,
	NotifyFinalFailure: true,
	NotifyReleased:     true,
	RateLimitPerMinute: 20,
}

func init() {
	config.GlobalConfig.Register("feishu_notify_setting", &feishuNotifySetting)
}

func GetFeishuNotifySetting() *FeishuNotifySetting {
	return &feishuNotifySetting
}

// ValidateFeishuNotifyOption validates one feishu_notify_setting.* option.
func ValidateFeishuNotifyOption(key, value string) error {
	field, ok := strings.CutPrefix(key, FeishuNotifyOptionPrefix)
	if !ok {
		return nil
	}
	value = strings.TrimSpace(value)
	switch field {
	case "enabled", "notify_intercept", "notify_final_failure", "notify_released":
		if _, err := strconv.ParseBool(value); err != nil {
			return fmt.Errorf("invalid boolean: %s", key)
		}
	case "webhook_secret":
		if value == "" {
			return nil
		}
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme != "https" {
			return fmt.Errorf("feishu webhook must be an https URL")
		}
		host := strings.ToLower(parsed.Hostname())
		if host != "open.feishu.cn" && host != "open.larksuite.com" {
			return fmt.Errorf("feishu webhook host must be open.feishu.cn or open.larksuite.com")
		}
	case "sign_secret":
		if len(value) > 256 {
			return fmt.Errorf("feishu sign secret is too long")
		}
	case "rate_limit_per_minute":
		number, err := strconv.Atoi(value)
		if err != nil || number < 1 || number > 600 {
			return fmt.Errorf("rate limit per minute must be between 1 and 600")
		}
	default:
		return fmt.Errorf("unknown feishu notify option: %s", key)
	}
	return nil
}
