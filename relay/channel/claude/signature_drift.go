package claude

import (
	"maps"
	"slices"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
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
// as they complete. The thinking text streams live, but the events carrying a
// signature are held until the block ends and its signature is checked, so a
// drifted signature never reaches the client. When a signature drifts past the
// limit in intercept mode, the client's stream ends right there with an error
// event, and the rest of the upstream response is still read (not forwarded)
// so diagnostics keep it whole and the intercept log shows the real usage.
// Once part of the answer has reached the client, that attempt is not retried
// (a retry would append a second answer to the same stream).
type StreamSignatureDrift struct {
	c          *gin.Context
	info       *relaycommon.RelayInfo
	claudeInfo *ClaudeResponseInfo
	blockTypes map[int]string
	signatures map[int]string
	held       map[int][]string
	// cutErr is set once a drifted signature ended the client's stream.
	cutErr     *types.NewAPIError
	delivered  bool
	usageFinal bool
	// canIntercept is false when every check is notify-only; then nothing is
	// held back and signatures are checked as they pass through.
	canIntercept bool
}

// NewStreamSignatureDrift returns nil when the check does not apply.
func NewStreamSignatureDrift(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo) *StreamSignatureDrift {
	if !service.SignatureDriftActive(c, info) {
		return nil
	}
	return &StreamSignatureDrift{
		c:            c,
		info:         info,
		claudeInfo:   claudeInfo,
		blockTypes:   map[int]string{},
		signatures:   map[int]string{},
		held:         map[int][]string{},
		canIntercept: service.SignatureCheckCanIntercept(c, info),
	}
}

// Admit takes one upstream event before it is handled and returns the events
// to handle now, in order. Once a thinking block has an event held back, the
// rest of that block is held with it until its stop event. When the signature
// fails the check, the held events are dropped and Admit returns the error the
// attempt fails with; from then on events are only read for their usage.
func (d *StreamSignatureDrift) Admit(data string) ([]string, *types.NewAPIError) {
	if d.cutErr != nil {
		var claudeResponse dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(data, &claudeResponse); err == nil {
			FormatClaudeResponseInfo(&claudeResponse, nil, d.claudeInfo)
			d.usageFinal = d.usageFinal || claudeResponse.Type == "message_delta" && claudeResponse.Usage != nil
		}
		return nil, nil
	}
	var event signatureDriftEvent
	if err := common.UnmarshalJsonStr(data, &event); err != nil {
		return []string{data}, nil
	}
	index := 0
	if event.Index != nil {
		index = *event.Index
	}
	switch event.Type {
	case "content_block_start":
		if event.ContentBlock == nil {
			break
		}
		d.blockTypes[index] = event.ContentBlock.Type
		if event.ContentBlock.Type == "thinking" && event.ContentBlock.Signature != "" {
			d.signatures[index] = event.ContentBlock.Signature
			if !d.canIntercept {
				break
			}
			d.held[index] = append(d.held[index], data)
			return nil, nil
		}
	case "content_block_delta":
		if event.Delta != nil && event.Delta.Type == "signature_delta" {
			d.signatures[index] += event.Delta.Signature
			if !d.canIntercept {
				break
			}
			d.held[index] = append(d.held[index], data)
			return nil, nil
		}
		if len(d.held[index]) > 0 {
			d.held[index] = append(d.held[index], data)
			return nil, nil
		}
	case "content_block_stop":
		// A thinking block that ends without a signature is checked as a
		// signature that cannot be decoded, so decode_failure_action applies.
		if d.blockTypes[index] != "thinking" {
			break
		}
		signature, held := d.signatures[index], d.held[index]
		delete(d.signatures, index)
		delete(d.held, index)
		check, intercept := service.CheckSignatureDrift(d.c, d.info, signature, index, d.claudeInfo.ResponseId)
		if !intercept {
			return append(held, data), nil
		}
		d.delivered = d.c.Writer.Written()
		d.cutErr = service.NewSignatureDriftError(check, d.delivered)
		return nil, d.cutErr
	}
	return []string{data}, nil
}

// Unfinished returns, in block order, the held events of thinking blocks the
// upstream never ended. Without a stop event there is no complete signature to
// check, so the caller passes them on as newapi does with any other event.
func (d *StreamSignatureDrift) Unfinished() []string {
	if d == nil || d.cutErr != nil || len(d.held) == 0 {
		return nil
	}
	indexes := slices.Sorted(maps.Keys(d.held))
	var events []string
	for _, index := range indexes {
		events = append(events, d.held[index]...)
	}
	clear(d.held)
	return events
}

// Delivered reports whether part of the stream had reached the client when it
// was cut off.
func (d *StreamSignatureDrift) Delivered() bool {
	return d.delivered
}

// EndClientStream sends the client the error that ends a cut-off stream at
// once, rather than after upstream finishes, and keeps the relay from sending
// it a second time.
func (d *StreamSignatureDrift) EndClientStream() {
	clientErr := service.SignatureDriftStreamError()
	service.RewriteNewAPIErrorWithGinContext(clientErr, d.c)
	clientErr.SetMessage(common.MessageWithRequestId(clientErr.Error(), d.c.GetString(common.RequestIdKey)))
	helper.WriteRelayStreamError(d.c, d.info.RelayFormat, clientErr)
	d.c.Set("native_response_committed", true)
}

// RecordWithheld keeps the usage of a cut-off attempt for the intercept log
// once the upstream response has been read to its end. Output tokens are
// estimated from the text received only when upstream never reported them.
func (d *StreamSignatureDrift) RecordWithheld() {
	if d == nil || d.cutErr == nil || d.claudeInfo == nil || d.claudeInfo.Usage == nil {
		return
	}
	usage := *d.claudeInfo.Usage
	usage.UsageSemantic = "anthropic"
	if !d.usageFinal {
		usage.CompletionTokens = max(usage.CompletionTokens, tokenkit.Estimate(d.info.UpstreamModelName, d.claudeInfo.ResponseText.String()))
	}
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	service.NoteSignatureDriftWithheld(d.c, &usage, !d.usageFinal, d.claudeInfo.ResponseId, d.delivered)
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
			service.NoteSignatureDriftWithheld(c, usage, false, claudeResponse.Id, false)
			return service.NewSignatureDriftError(check, false)
		}
	}
	return nil
}
