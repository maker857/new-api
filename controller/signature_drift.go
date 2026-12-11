package controller

import (
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/sigdrift"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// GetSignatureDriftPresets returns what the settings page needs to preview the
// 429 a withheld non-stream response fails with.
func GetSignatureDriftPresets(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"rate_limit_template": operation_setting.SignatureDriftRateLimitTemplate,
		"tier_itpm":           operation_setting.SignatureDriftTierITPM(),
	}})
}

// DecodeSignatureDrift decodes a pasted thinking signature so administrators
// can check the parser and calibrate the drift limits. With a request id it
// also reports the drift from that request's receive time and whether the
// current limits would flag it.
func DecodeSignatureDrift(c *gin.Context) {
	var request struct {
		Signature string `json:"signature"`
		RequestId string `json:"request_id"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || strings.TrimSpace(request.Signature) == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	signature := strings.TrimSpace(request.Signature)
	header, err := sigdrift.Decode(signature)
	data := gin.H{
		"signature_length": len(signature),
		"model":            header.Model,
		"marker":           header.Marker,
		"identity":         header.Identity,
	}
	if header.Version != 0 {
		data["version"] = header.Version
	}
	if header.HasPlatform {
		data["platform"] = header.Platform
	}
	if err != nil {
		data["error"] = err.Error()
	}
	if header.IssuedAt.IsZero() {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
		return
	}
	data["issued_at"] = header.IssuedAt.Unix()
	base, baseSource := time.Now(), "now"
	if requestTime, ok := sigdrift.RequestIDTime(strings.TrimSpace(request.RequestId)); ok {
		base, baseSource = requestTime, "request_id"
		data["request_time_ms"] = requestTime.UnixMilli()
	}
	data["base_source"] = baseSource
	data["drift_ms"] = header.IssuedAt.Sub(base).Milliseconds()
	setting := operation_setting.GetSignatureDriftSetting()
	limits := sigdrift.Thresholds{MaxEarlySeconds: setting.MaxEarlySeconds, MaxLateSeconds: setting.MaxLateSeconds}
	// Without the real check time, the late side is judged against the base.
	exceeded, direction := limits.Exceeded(header.IssuedAt, base, base)
	data["exceeded"], data["direction"] = exceeded, direction
	data["max_early_seconds"], data["max_late_seconds"] = setting.MaxEarlySeconds, setting.MaxLateSeconds
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

// signatureOfficialKeyLast4JSON lists the saved keys' last four characters so
// the settings page can show which keys are stored without revealing them.
func signatureOfficialKeyLast4JSON() string {
	keys := operation_setting.GetSignatureDriftSetting().OfficialAPIKeys()
	last4 := make([]string, 0, len(keys))
	for _, key := range keys {
		if len(key) <= 4 {
			last4 = append(last4, key)
			continue
		}
		last4 = append(last4, key[len(key)-4:])
	}
	encoded, err := common.Marshal(last4)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

// TestSignatureOfficialKeys makes real requests to Anthropic with each key,
// the same way the live check will. Keys and proxy come from the form so they
// can be tested before saving; empty keys mean the saved ones. Each result
// names the key's last four characters so keys can be told apart.
func TestSignatureOfficialKeys(c *gin.Context) {
	var request struct {
		Model string   `json:"model"`
		Keys  []string `json:"keys"`
		// Proxy is the proxy field as typed; nil uses the saved proxy.
		Proxy *string `json:"proxy"`
	}
	_ = common.DecodeJson(c.Request.Body, &request)
	modelName := strings.TrimSpace(request.Model)
	if modelName == "" {
		modelName = "claude-opus-4-8"
	}
	proxy := operation_setting.GetSignatureDriftSetting().OfficialProxy
	if request.Proxy != nil {
		proxy = strings.TrimSpace(*request.Proxy)
		if err := operation_setting.ValidateSignatureDriftOptions(map[string]string{operation_setting.SignatureDriftOptionPrefix + "official_proxy": proxy}); err != nil {
			common.ApiErrorMsg(c, err.Error())
			return
		}
	}
	keys := make([]string, 0, len(request.Keys))
	for _, key := range request.Keys {
		if key = strings.TrimSpace(key); key != "" {
			keys = append(keys, key)
		}
	}
	results := service.TestOfficialKeys(c.Request.Context(), keys, modelName, proxy)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"results": results}})
}

// TestFeishuNotify sends the sample alert of one intercept kind with the saved
// Feishu settings: "official" for a forged signature, anything else for a time
// drift.
func TestFeishuNotify(c *gin.Context) {
	var request struct {
		Kind string `json:"kind"`
	}
	_ = common.DecodeJson(c.Request.Body, &request)
	err := service.SendFeishuMessage(service.SignatureDriftFeishuSample(request.Kind == "official"))
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
