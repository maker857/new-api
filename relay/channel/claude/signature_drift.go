package claude

import (
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
)

// signatureDriftEvent is the part of a Claude stream event the check reads.
type signatureDriftEvent struct {
	Type         string `json:"type"`
	Index        *int   `json:"index"`
	ContentBlock *struct {
		Type      string `json:"type"`
		Signature string `json:"signature"`
	} `json:"content_block"`
	Delta *struct {
		Type      string `json:"type"`
		Signature string `json:"signature"`
	} `json:"delta"`
}

// StreamSignatureDrift checks the thinking signatures of one streamed attempt
// as they complete. Content is not held back: when a signature drifts past the
// limit in intercept mode, the stream is cut off with an error event. Because
// part of the answer has already reached the client, that attempt is not
// retried (a retry would append a second answer to the same stream).
type StreamSignatureDrift struct {
	c          *gin.Context
	info       *relaycommon.RelayInfo
	claudeInfo *ClaudeResponseInfo
	blockTypes map[int]string
	signatures map[int]string
}

// NewStreamSignatureDrift returns nil when the check does not apply.
func NewStreamSignatureDrift(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo) *StreamSignatureDrift {
	if !service.SignatureDriftActive(c, info) {
		return nil
	}
	return &StreamSignatureDrift{
		c:          c,
		info:       info,
		claudeInfo: claudeInfo,
		blockTypes: map[int]string{},
		signatures: map[int]string{},
	}
}

// AfterEvent inspects an event that has already been handled. It returns an
// error when the stream must be cut off.
func (d *StreamSignatureDrift) AfterEvent(data string) *types.NewAPIError {
	var event signatureDriftEvent
	if err := common.UnmarshalJsonStr(data, &event); err != nil {
		return nil
	}
	index := 0
	if event.Index != nil {
		index = *event.Index
	}
	switch event.Type {
	case "content_block_start":
		if event.ContentBlock == nil {
			return nil
		}
		d.blockTypes[index] = event.ContentBlock.Type
		if event.ContentBlock.Type == "thinking" && event.ContentBlock.Signature != "" {
			d.signatures[index] = event.ContentBlock.Signature
		}
	case "content_block_delta":
		if event.Delta != nil && event.Delta.Type == "signature_delta" {
			d.signatures[index] += event.Delta.Signature
		}
	case "content_block_stop":
		// A thinking block that ends without a signature is checked as a
		// signature that cannot be decoded, so decode_failure_action applies.
		if d.blockTypes[index] != "thinking" {
			return nil
		}
		signature := d.signatures[index]
		delete(d.signatures, index)
		check, intercept := service.CheckSignatureDrift(d.c, d.info, signature, index, d.claudeInfo.ResponseId)
		if !intercept {
			return nil
		}
		delivered := d.c.Writer.Written()
		service.NoteSignatureDriftWithheld(d.c, withheldUsage(d.info, d.claudeInfo), d.claudeInfo.ResponseId, delivered)
		return service.NewSignatureDriftError(check, delivered)
	}
	return nil
}

// withheldUsage is the upstream usage of a cut-off attempt. Output tokens are
// estimated from the text received so far because the stream stops before
// upstream reports them.
func withheldUsage(info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo) *dto.Usage {
	if claudeInfo == nil || claudeInfo.Usage == nil {
		return nil
	}
	usage := *claudeInfo.Usage
	usage.UsageSemantic = "anthropic"
	usage.CompletionTokens = max(usage.CompletionTokens, tokenkit.Estimate(info.UpstreamModelName, claudeInfo.ResponseText.String()))
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	return &usage
}

// checkClaudeResponseSignatures checks every thinking signature of a complete
// (non-stream) response before it is written. Nothing has been sent yet, so a
// drifted response is withheld and fails with the configured status, which the
// ordinary retry rules then act on.
func checkClaudeResponseSignatures(c *gin.Context, info *relaycommon.RelayInfo, claudeResponse *dto.ClaudeResponse, usage *dto.Usage) *types.NewAPIError {
	if !service.SignatureDriftActive(c, info) {
		return nil
	}
	for i, block := range claudeResponse.Content {
		if block.Type != "thinking" {
			continue
		}
		check, intercept := service.CheckSignatureDrift(c, info, block.Signature, i, claudeResponse.Id)
		if intercept {
			service.NoteSignatureDriftWithheld(c, usage, claudeResponse.Id, false)
			return service.NewSignatureDriftError(check, false)
		}
	}
	return nil
}
