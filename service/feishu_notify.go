package service

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/bytedance/gopkg/util/gopool"
)

// FeishuMessage is one administrator alert sent to the Feishu custom bot.
type FeishuMessage struct {
	Title string
	Lines []string
}

type feishuLimiter struct {
	mu          sync.Mutex
	windowStart time.Time
	sent        int
	suppressed  int
	flushArmed  bool
}

var feishuRateLimiter feishuLimiter

// feishuSign follows the Feishu custom bot signature: the HMAC-SHA256 key is
// "timestamp\nsecret" and the signed message is empty.
func feishuSign(timestamp int64, secret string) string {
	mac := hmac.New(sha256.New, []byte(strconv.FormatInt(timestamp, 10)+"\n"+secret))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func buildFeishuPayload(message FeishuMessage, secret string, now time.Time) ([]byte, error) {
	content := make([][]map[string]string, 0, len(message.Lines))
	for _, line := range message.Lines {
		content = append(content, []map[string]string{{"tag": "text", "text": line}})
	}
	payload := map[string]any{
		"msg_type": "post",
		"content": map[string]any{
			"post": map[string]any{
				"zh_cn": map[string]any{"title": message.Title, "content": content},
			},
		},
	}
	if secret != "" {
		timestamp := now.Unix()
		payload["timestamp"] = strconv.FormatInt(timestamp, 10)
		payload["sign"] = feishuSign(timestamp, secret)
	}
	return common.Marshal(payload)
}

// SendFeishuMessage posts one message synchronously. It is used directly by the
// settings test button; alerts go through NotifyFeishu.
func SendFeishuMessage(message FeishuMessage) error {
	setting := operation_setting.GetFeishuNotifySetting()
	webhook := strings.TrimSpace(setting.WebhookSecret)
	if webhook == "" {
		return fmt.Errorf("feishu webhook is not configured")
	}
	if err := operation_setting.ValidateFeishuNotifyOption(operation_setting.FeishuNotifyOptionPrefix+"webhook_secret", webhook); err != nil {
		return err
	}
	body, err := buildFeishuPayload(message, strings.TrimSpace(setting.SignSecret), time.Now())
	if err != nil {
		return err
	}
	if err := ValidateSSRFProtectedFetchURL(webhook); err != nil {
		return fmt.Errorf("request rejected: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, webhook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := *GetSSRFProtectedHTTPClient()
	client.Timeout = 10 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("feishu request failed: %v", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("feishu returned status %d", resp.StatusCode)
	}
	var result struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := common.Unmarshal(respBody, &result); err == nil && result.Code != 0 {
		return fmt.Errorf("feishu returned code %d: %s", result.Code, result.Msg)
	}
	return nil
}

// NotifyFeishu sends an alert in the background. Alerts above the per-minute
// limit are counted and reported in one summary when the minute ends.
func NotifyFeishu(message FeishuMessage) {
	setting := operation_setting.GetFeishuNotifySetting()
	if !setting.Enabled || strings.TrimSpace(setting.WebhookSecret) == "" {
		return
	}
	limit := max(setting.RateLimitPerMinute, 1)
	now := time.Now()
	limiter := &feishuRateLimiter
	limiter.mu.Lock()
	if now.Sub(limiter.windowStart) >= time.Minute {
		limiter.windowStart, limiter.sent = now, 0
	}
	if limiter.sent >= limit {
		limiter.suppressed++
		if !limiter.flushArmed {
			limiter.flushArmed = true
			time.AfterFunc(time.Minute-now.Sub(limiter.windowStart), flushFeishuSuppressed)
		}
		limiter.mu.Unlock()
		return
	}
	limiter.sent++
	limiter.mu.Unlock()
	sendFeishuAsync(message)
}

func flushFeishuSuppressed() {
	limiter := &feishuRateLimiter
	limiter.mu.Lock()
	count := limiter.suppressed
	limiter.suppressed, limiter.flushArmed = 0, false
	limiter.windowStart, limiter.sent = time.Now(), 1
	limiter.mu.Unlock()
	if count == 0 {
		return
	}
	sendFeishuAsync(FeishuMessage{
		Title: "【通知合并】",
		Lines: []string{fmt.Sprintf("过去 1 分钟内另有 %d 条通知超过发送频率上限，已合并，请到使用日志中查看。", count)},
	})
}

func sendFeishuAsync(message FeishuMessage) {
	gopool.Go(func() {
		var err error
		for attempt := range 3 {
			if attempt > 0 {
				time.Sleep(time.Duration(attempt) * 2 * time.Second)
			}
			if err = SendFeishuMessage(message); err == nil {
				return
			}
		}
		common.SysError(common.LogText("feishu notify failed: %s", err.Error()))
	})
}
