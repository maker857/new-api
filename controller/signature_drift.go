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

// TestFeishuNotify sends one test message with the saved Feishu settings.
func TestFeishuNotify(c *gin.Context) {
	err := service.SendFeishuMessage(service.FeishuMessage{
		Title: "【测试通知】",
		Lines: []string{"这是一条来自 new-api 的测试消息。", "发送时间：" + time.Now().Format("2006-01-02 15:04:05 (MST -07:00)")},
	})
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
