package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// Official verification verdicts.
const (
	OfficialVerdictGenuine    = "genuine"
	OfficialVerdictForged     = "forged"
	OfficialVerdictUnverified = "unverified"
	// OfficialVerdictPending marks a notify-mode check still running when the
	// log was written; the log is updated with its verdict.
	OfficialVerdictPending = "pending"
)

// OfficialVerifyResult is the outcome of checking one thinking signature with
// Anthropic's count_tokens endpoint. Detail never contains the API key.
type OfficialVerifyResult struct {
	Verdict   string `json:"verdict"`
	Status    int    `json:"status,omitempty"`
	LatencyMs int64  `json:"latency_ms"`
	Detail    string `json:"detail,omitempty"`
	Attempts  int    `json:"attempts,omitempty"`
	Cached    bool   `json:"cached,omitempty"`
}

// officialVerifyBaseURL is fixed; tests replace it with a local server.
var officialVerifyBaseURL = "https://api.anthropic.com"

// The signature is placed in a fixed two-turn conversation, so no client
// content is ever sent. Only the signature itself is checked.
const (
	officialVerifyQuestion = "Explain quantum entanglement in one paragraph."
	officialVerifyAnswer   = "Quantum entanglement is a phenomenon in which two or more particles come to share a single, joint quantum state, so that the system as a whole is fully described while the individual particles are not."
	officialVerifyFollowUp = "能否用更简单的语言解释？"
)

var officialVerifyState = struct {
	next  atomic.Uint64
	mu    sync.Mutex
	cache map[string]officialCacheEntry
}{cache: map[string]officialCacheEntry{}}

type officialCacheEntry struct {
	result  OfficialVerifyResult
	expires time.Time
}

const (
	officialCacheTTL     = 10 * time.Minute
	officialCacheMaxSize = 10000
)

func officialCacheKey(modelName, signature string) string {
	sum := sha256.Sum256([]byte(modelName + "\x00" + signature))
	return hex.EncodeToString(sum[:16])
}

// pickOfficialKey rotates through the configured keys. A key Anthropic
// rejects (401 or 403) is not taken out of rotation: it may be a rejected
// source IP or a permission on one model, and other keys stay valid.
func pickOfficialKey(keys []string) string {
	start := officialVerifyState.next.Add(1)
	return keys[int(start)%len(keys)]
}

// classifyOfficialResponse maps a count_tokens response to a verdict. A
// signature that is bound to another conversation decrypted correctly, so it
// is genuine; one the API cannot read at all is forged.
func classifyOfficialResponse(status int, body []byte) (string, string) {
	if status == http.StatusOK {
		return OfficialVerdictGenuine, ""
	}
	var parsed struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = common.Unmarshal(body, &parsed)
	message := parsed.Error.Message
	if message == "" {
		message = string(body)
	}
	detail := message
	if parsed.Error.Type != "" {
		detail = parsed.Error.Type + ": " + message
	}
	if runes := []rune(detail); len(runes) > 300 {
		detail = string(runes[:300]) + "…"
	}
	if status != http.StatusBadRequest {
		return OfficialVerdictUnverified, detail
	}
	lower := strings.ToLower(message)
	if strings.Contains(lower, "different conversation") {
		return OfficialVerdictGenuine, detail
	}
	if strings.Contains(lower, "signature") && strings.Contains(lower, "thinking") {
		return OfficialVerdictForged, detail
	}
	return OfficialVerdictUnverified, detail
}

// VerifySignatureOfficial asks Anthropic's free count_tokens endpoint whether
// a thinking signature is genuine. Every failure of the check itself (no key,
// busy, timeout, an unexpected answer) is reported as unverified so the caller
// lets the response through.
func VerifySignatureOfficial(ctx context.Context, modelName, signature string) OfficialVerifyResult {
	started := time.Now()
	attempts := 0
	unverified := func(status int, detail string) OfficialVerifyResult {
		return OfficialVerifyResult{Verdict: OfficialVerdictUnverified, Status: status, Detail: detail, LatencyMs: time.Since(started).Milliseconds(), Attempts: attempts}
	}
	if strings.TrimSpace(signature) == "" {
		return unverified(0, "empty signature")
	}
	setting := operation_setting.GetSignatureDriftSetting()
	keys := setting.OfficialAPIKeys()
	if len(keys) == 0 {
		return unverified(0, "no official API key configured")
	}

	cacheKey := officialCacheKey(modelName, signature)
	officialVerifyState.mu.Lock()
	if entry, ok := officialVerifyState.cache[cacheKey]; ok && time.Now().Before(entry.expires) {
		officialVerifyState.mu.Unlock()
		cached := entry.result
		cached.Cached, cached.LatencyMs = true, 0
		return cached
	}
	officialVerifyState.mu.Unlock()

	body, err := officialVerifyBody(modelName, signature)
	if err != nil {
		return unverified(0, err.Error())
	}
	client, err := GetHttpClientWithProxy(setting.OfficialProxy)
	if err != nil {
		return unverified(0, "proxy: "+err.Error())
	}
	timeout := time.Duration(max(setting.OfficialTimeoutMs, 500)) * time.Millisecond
	maxAttempts := max(setting.OfficialRetryTimes, 0) + 1

	var status int
	var responseBody []byte
	for attempt := 1; ; attempt++ {
		attempts++
		key := pickOfficialKey(keys)
		var failure string
		status, responseBody, failure = callOfficialCountTokens(ctx, client, key, body, timeout)
		retryable := failure != "" || isRetryableOfficialStatus(status)
		if !retryable || attempt >= maxAttempts || ctx.Err() != nil {
			if failure != "" {
				return unverified(0, failure)
			}
			break
		}
		select {
		case <-ctx.Done():
			return unverified(status, "canceled")
		case <-time.After(officialRetryBackoff(attempt)):
		}
	}
	verdict, detail := classifyOfficialResponse(status, responseBody)
	result := OfficialVerifyResult{Verdict: verdict, Status: status, Detail: detail, LatencyMs: time.Since(started).Milliseconds(), Attempts: attempts}
	if verdict != OfficialVerdictUnverified {
		officialVerifyState.mu.Lock()
		if len(officialVerifyState.cache) >= officialCacheMaxSize {
			clear(officialVerifyState.cache)
		}
		officialVerifyState.cache[cacheKey] = officialCacheEntry{result: result, expires: time.Now().Add(officialCacheTTL)}
		officialVerifyState.mu.Unlock()
	}
	return result
}

// officialVerifyBody is the fixed conversation every authenticity check sends:
// only the signature changes.
func officialVerifyBody(modelName, signature string) ([]byte, error) {
	return common.Marshal(map[string]any{
		"model": modelName,
		"messages": []any{
			map[string]any{"role": "user", "content": officialVerifyQuestion},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "thinking", "thinking": "", "signature": signature},
				map[string]any{"type": "text", "text": officialVerifyAnswer},
			}},
			map[string]any{"role": "user", "content": officialVerifyFollowUp},
		},
	})
}

// callOfficialCountTokens sends one count_tokens request with its own timeout.
// A non-empty failure means no answer arrived (timeout or network error).
func callOfficialCountTokens(ctx context.Context, client *http.Client, key string, body []byte, timeout time.Duration) (int, []byte, string) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, officialVerifyBaseURL+"/v1/messages/count_tokens", bytes.NewReader(body))
	if err != nil {
		return 0, nil, err.Error()
	}
	request.Header.Set("content-type", "application/json")
	request.Header.Set("x-api-key", key)
	request.Header.Set("anthropic-version", "2023-06-01")
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, "timeout"
		}
		return 0, nil, "request failed"
	}
	defer response.Body.Close()
	responseBody, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	return response.StatusCode, responseBody, ""
}

// isRetryableOfficialStatus matches the remote precheck: rate limits and
// server errors may pass on a retry; a 400 verdict or a rejected key will not.
func isRetryableOfficialStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

func officialRetryBackoff(attempt int) time.Duration {
	return time.Duration(attempt) * 200 * time.Millisecond
}

// OfficialCheckMaxWait is the longest one official check can take with every
// retry, used to bound how long a log write waits for it.
func OfficialCheckMaxWait() time.Duration {
	setting := operation_setting.GetSignatureDriftSetting()
	attempts := max(setting.OfficialRetryTimes, 0) + 1
	wait := time.Duration(max(setting.OfficialTimeoutMs, 500)) * time.Millisecond * time.Duration(attempts)
	for attempt := 1; attempt < attempts; attempt++ {
		wait += officialRetryBackoff(attempt)
	}
	return wait
}

// OfficialKeyTestResult is one key's connectivity result for the settings
// page. Last4 lets the administrator reconcile which key was tested.
type OfficialKeyTestResult struct {
	Last4     string `json:"last4"`
	OK        bool   `json:"ok"`
	Status    int    `json:"status,omitempty"`
	LatencyMs int64  `json:"latency_ms"`
	Detail    string `json:"detail,omitempty"`
}

// officialTestTimeout mirrors the remote precheck: a test may wait longer
// than a live check, which must not hold the client.
const officialTestTimeout = 15 * time.Second

func officialKeyLast4(key string) string {
	if len(key) <= 4 {
		return key
	}
	return key[len(key)-4:]
}

// TestOfficialKeys tests every given key in turn, or the saved keys when none
// is given. proxy is the proxy to test with, which may not be saved yet.
func TestOfficialKeys(ctx context.Context, keys []string, modelName, proxy string) []OfficialKeyTestResult {
	if len(keys) == 0 {
		keys = operation_setting.GetSignatureDriftSetting().OfficialAPIKeys()
	}
	if len(keys) == 0 {
		return []OfficialKeyTestResult{{Detail: "no official API key configured"}}
	}
	client, err := GetHttpClientWithProxy(proxy)
	if err != nil {
		return []OfficialKeyTestResult{{Detail: "proxy: " + err.Error()}}
	}
	results := make([]OfficialKeyTestResult, 0, len(keys))
	for _, key := range keys {
		results = append(results, testOfficialKey(ctx, client, strings.TrimSpace(key), modelName))
	}
	return results
}

// testOfficialKey sends the minimal count_tokens request the remote precheck
// uses: a key that answers proves key, proxy and network all work.
func testOfficialKey(ctx context.Context, client *http.Client, key, modelName string) (result OfficialKeyTestResult) {
	result.Last4 = officialKeyLast4(key)
	if key == "" {
		result.Detail = "empty key"
		return result
	}
	started := time.Now()
	defer func() { result.LatencyMs = time.Since(started).Milliseconds() }()

	body, err := common.Marshal(map[string]any{
		"model":    modelName,
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if err != nil {
		result.Detail = err.Error()
		return result
	}
	status, responseBody, failure := callOfficialCountTokens(ctx, client, key, body, officialTestTimeout)
	result.Status = status
	if failure != "" {
		result.Detail = failure
		return result
	}
	if status == http.StatusOK {
		result.OK = true
		return result
	}
	_, result.Detail = classifyOfficialResponse(status, responseBody)
	return result
}
