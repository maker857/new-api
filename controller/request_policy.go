package controller

import (
	"maps"
	"net/http"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// signatureOfficialKeyOption holds Anthropic API keys; it is never returned.
const signatureOfficialKeyOption = operation_setting.SignatureDriftOptionPrefix + "official_api_key"

func GetRequestPolicy(c *gin.Context) {
	options := maps.Clone(model.CurrentRequestPolicy().Options)
	delete(options, signatureOfficialKeyOption)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"options": options}})
}

func UpdateRequestPolicy(c *gin.Context) {
	var request struct {
		Options map[string]string `json:"options"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := model.UpdateRequestPolicyOptions(request.Options); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	GetRequestPolicy(c)
}
