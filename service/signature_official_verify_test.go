package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func withSignatureDriftSetting(t *testing.T, mutate func(s *operation_setting.SignatureDriftSetting)) {
	t.Helper()
	setting := operation_setting.GetSignatureDriftSetting()
	saved := *setting
	t.Cleanup(func() { *setting = saved })
	mutate(setting)
}

func TestSignaturePolicyResolve(t *testing.T) {
	eve := operation_setting.ChannelPolicy{
		Name: "EVE", Enabled: true, ChannelIDs: []int{140, 193},
		Customers: []operation_setting.PolicyCustomerRow{
			{UserIDs: []int{12, 35}, DriftMode: "enforce", VerifyMode: "enforce"},
			{UserIDs: []int{99}, DriftMode: "off", VerifyMode: "off"},
		},
		Others: operation_setting.PolicyCustomerRow{DriftMode: "notify", VerifyMode: "notify"},
	}
	all := operation_setting.ChannelPolicy{
		Name: "All", Enabled: true, AllChannels: true,
		Others: operation_setting.PolicyCustomerRow{DriftMode: "notify", VerifyMode: "off"},
	}
	cases := []struct {
		name      string
		channel   int
		user      int
		wantOK    bool
		wantName  string
		wantDrift string
	}{
		{"listed customer uses their row", 140, 12, true, "EVE", "enforce"},
		{"unlisted customer uses the other-customers row", 193, 50, true, "EVE", "notify"},
		{"row with both checks off is not checked", 140, 99, false, "EVE", "off"},
		{"channel in no specific policy falls back to all channels", 201, 12, true, "All", "notify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) {
				s.Enabled = true
				s.ChannelPolicies = []operation_setting.ChannelPolicy{eve, all}
			})
			match, ok := operation_setting.GetSignatureDriftSetting().Resolve(tc.channel, tc.user, "claude-opus-5-5")
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantName, match.PolicyName)
			assert.Equal(t, tc.wantDrift, match.DriftMode)
		})
	}

	t.Run("never-saved policies keep the legacy channel scope and mode", func(t *testing.T) {
		withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) {
			s.Enabled, s.Mode, s.ChannelIds, s.ChannelPolicies = true, "enforce", "140", nil
		})
		match, ok := operation_setting.GetSignatureDriftSetting().Resolve(140, 1, "m")
		require.True(t, ok)
		assert.Equal(t, "enforce", match.DriftMode)
		assert.Equal(t, "off", match.VerifyMode)
		_, ok = operation_setting.GetSignatureDriftSetting().Resolve(141, 1, "m")
		assert.False(t, ok)
	})

	t.Run("an empty saved list checks nothing", func(t *testing.T) {
		withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) {
			s.Enabled, s.ChannelIds, s.ChannelPolicies = true, "", []operation_setting.ChannelPolicy{}
		})
		_, ok := operation_setting.GetSignatureDriftSetting().Resolve(140, 1, "m")
		assert.False(t, ok)
	})
}

func TestValidateChannelPoliciesRejectsAmbiguousRows(t *testing.T) {
	row := func(ids ...int) operation_setting.PolicyCustomerRow {
		return operation_setting.PolicyCustomerRow{UserIDs: ids, DriftMode: "notify", VerifyMode: "off"}
	}
	policy := func(name string, channels ...int) operation_setting.ChannelPolicy {
		return operation_setting.ChannelPolicy{Name: name, Enabled: true, ChannelIDs: channels, Others: row()}
	}
	twoRows := policy("A", 1)
	twoRows.Customers = []operation_setting.PolicyCustomerRow{row(5), row(5)}
	emptyRow := policy("A", 1)
	emptyRow.Customers = []operation_setting.PolicyCustomerRow{row()}
	badMode := policy("A", 1)
	badMode.Others.DriftMode = "observe"
	allA, allB := policy("A"), policy("B")
	allA.AllChannels, allB.AllChannels = true, true

	cases := map[string][]operation_setting.ChannelPolicy{
		"channel in two policies":    {policy("A", 1, 2), policy("B", 2)},
		"two all-channel policies":   {allA, allB},
		"policy without channels":    {policy("A")},
		"user in two rows":           {twoRows},
		"customer row without users": {emptyRow},
		"unknown mode":               {badMode},
	}
	for name, policies := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Error(t, operation_setting.ValidateChannelPolicies(policies))
		})
	}
	assert.NoError(t, operation_setting.ValidateChannelPolicies([]operation_setting.ChannelPolicy{policy("A", 1), allA}))
}

func TestVerifySignatureOfficial(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		wantVerdict string
	}{
		{"accepted signature is genuine", 200, `{"input_tokens":42}`, OfficialVerdictGenuine},
		{"signature bound to another conversation is genuine", 400,
			`{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0: Invalid ` + "`signature`" + ` in ` + "`thinking`" + ` block. The block is bound to a different conversation."}}`,
			OfficialVerdictGenuine},
		{"unreadable signature is forged", 400,
			`{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0: Invalid ` + "`signature`" + ` in ` + "`thinking`" + ` block"}}`,
			OfficialVerdictForged},
		{"other request errors are not verified", 400,
			`{"type":"error","error":{"type":"invalid_request_error","message":"model: not found"}}`,
			OfficialVerdictUnverified},
		{"server errors are not verified", 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, OfficialVerdictUnverified},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent map[string]any
			var gotKey string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/v1/messages/count_tokens", r.URL.Path)
				gotKey = r.Header.Get("x-api-key")
				body, _ := io.ReadAll(r.Body)
				require.NoError(t, common.Unmarshal(body, &sent))
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			savedURL := officialVerifyBaseURL
			officialVerifyBaseURL = server.URL
			t.Cleanup(func() { officialVerifyBaseURL = savedURL })
			officialVerifyState.mu.Lock()
			clear(officialVerifyState.cache)
			officialVerifyState.mu.Unlock()
			withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) {
				s.OfficialAPIKey, s.OfficialTimeoutMs, s.OfficialRetryTimes, s.OfficialProxy = "sk-test", 3000, 0, ""
			})

			result := VerifySignatureOfficial(context.Background(), "claude-opus-5", "sig-"+tc.name)

			assert.Equal(t, tc.wantVerdict, result.Verdict)
			assert.Equal(t, tc.status, result.Status)
			assert.Equal(t, "sk-test", gotKey)
			// Only the fixed template and the signature are sent.
			assert.Equal(t, "claude-opus-5", sent["model"])
			assert.NotContains(t, sent, "max_tokens")
			messages := sent["messages"].([]any)
			require.Len(t, messages, 3)
			thinking := messages[1].(map[string]any)["content"].([]any)[0].(map[string]any)
			assert.Equal(t, "sig-"+tc.name, thinking["signature"])
		})
	}

	t.Run("a timeout or 5xx is retried the configured number of times", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			retries   int
			firstSlow bool
			wantCalls int32
			want      string
		}{
			{name: "timeout then forged", retries: 1, firstSlow: true, wantCalls: 2, want: OfficialVerdictForged},
			{name: "529 then forged", retries: 1, wantCalls: 2, want: OfficialVerdictForged},
			{name: "no retries leaves it unverified", retries: 0, wantCalls: 1, want: OfficialVerdictUnverified},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					if calls.Add(1) == 1 {
						if tc.firstSlow {
							time.Sleep(800 * time.Millisecond)
						}
						w.WriteHeader(529)
						_, _ = w.Write([]byte(`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`))
						return
					}
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"Invalid ` + "`signature`" + ` in ` + "`thinking`" + ` block"}}`))
				}))
				defer server.Close()
				savedURL := officialVerifyBaseURL
				officialVerifyBaseURL = server.URL
				t.Cleanup(func() { officialVerifyBaseURL = savedURL })
				withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) {
					s.OfficialAPIKey, s.OfficialTimeoutMs, s.OfficialRetryTimes, s.OfficialProxy = "sk-retry", 500, tc.retries, ""
				})

				result := VerifySignatureOfficial(context.Background(), "m", "sig-retry-"+t.Name())

				assert.Equal(t, tc.want, result.Verdict)
				assert.Equal(t, tc.wantCalls, calls.Load())
			})
		}
	})

	t.Run("no key configured is not verified and sends nothing", func(t *testing.T) {
		withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) { s.OfficialAPIKey = "" })
		result := VerifySignatureOfficial(context.Background(), "m", "sig")
		assert.Equal(t, OfficialVerdictUnverified, result.Verdict)
	})

	t.Run("the key test reports the last four, the status and the latency", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			status     int
			body       string
			wantOK     bool
			wantStatus int
			wantDetail string
		}{
			{name: "working key", status: http.StatusOK, body: `{"input_tokens":7}`, wantOK: true, wantStatus: 200},
			{name: "rejected key", status: http.StatusUnauthorized, body: `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, wantStatus: 401, wantDetail: "authentication_error: invalid x-api-key"},
			{name: "blocked request", status: http.StatusForbidden, body: `{"type":"error","error":{"type":"permission_error","message":"Request not allowed"}}`, wantStatus: 403, wantDetail: "permission_error: Request not allowed"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var sent map[string]any
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					require.NoError(t, common.Unmarshal(body, &sent))
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer server.Close()
				savedURL := officialVerifyBaseURL
				officialVerifyBaseURL = server.URL
				t.Cleanup(func() { officialVerifyBaseURL = savedURL })

				results := TestOfficialKeys(context.Background(), []string{"sk-typed-1234"}, "m", "")

				require.Len(t, results, 1)
				assert.Equal(t, "1234", results[0].Last4)
				assert.Equal(t, tc.wantOK, results[0].OK)
				assert.Equal(t, tc.wantStatus, results[0].Status)
				assert.Contains(t, results[0].Detail, tc.wantDetail)
				// Only the minimal request is sent, the one the remote precheck uses.
				assert.Equal(t, "m", sent["model"])
				require.Len(t, sent["messages"].([]any), 1)
				assert.Contains(t, results[0].Last4, "1234")
			})
		}
	})

	t.Run("saved keys are tested when none is typed", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"Invalid signature in thinking block"}}`))
		}))
		defer server.Close()
		savedURL := officialVerifyBaseURL
		officialVerifyBaseURL = server.URL
		t.Cleanup(func() { officialVerifyBaseURL = savedURL })
		withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) {
			s.OfficialAPIKey, s.OfficialProxy = "sk-one-aaaa\nsk-two-bbbb", ""
		})

		results := TestOfficialKeys(context.Background(), nil, "m", "")

		require.Len(t, results, 2)
		assert.Equal(t, "aaaa", results[0].Last4)
		assert.Equal(t, "bbbb", results[1].Last4)
		assert.False(t, results[0].OK, "a 400 on the minimal request fails the test")
	})

	t.Run("no saved key reports nothing to test", func(t *testing.T) {
		withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) { s.OfficialAPIKey = "" })
		results := TestOfficialKeys(context.Background(), nil, "m", "")
		require.Len(t, results, 1)
		assert.False(t, results[0].OK)
		assert.Equal(t, "no official API key configured", results[0].Detail)
	})
}

// In notify mode the official check runs beside the response: the check
// returns before Anthropic answers, the log is written with a pending verdict,
// and the stored log is updated with the verdict when it arrives.
func TestNotifyModeOfficialCheckDoesNotHoldTheResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	release := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"Invalid signature in thinking block"}}`))
	}))
	defer server.Close()
	defer close(release)
	savedURL := officialVerifyBaseURL
	officialVerifyBaseURL = server.URL
	t.Cleanup(func() { officialVerifyBaseURL = savedURL })
	withSignatureDriftSetting(t, func(s *operation_setting.SignatureDriftSetting) {
		s.Enabled, s.OfficialAPIKey, s.OfficialProxy = true, "sk-notify", ""
		s.OfficialTimeoutMs, s.OfficialRetryTimes = 5000, 0
		s.ChannelPolicies = []operation_setting.ChannelPolicy{{
			Name: "p", Enabled: true, ChannelIDs: []int{7},
			Others: operation_setting.PolicyCustomerRow{DriftMode: "off", VerifyMode: "notify"},
		}}
	})
	previousLogDB := model.LOG_DB
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "logs.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	model.LOG_DB = db
	t.Cleanup(func() { model.LOG_DB = previousLogDB })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set(common.RequestIdKey, "req-notify-1")
	c.Set("channel_id", 7)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	RequestPolicy(c).BeginAttempt(&model.Channel{Id: 7}, "default")
	info := &relaycommon.RelayInfo{OriginModelName: "claude-opus-5", StartTime: time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-5"}}

	started := time.Now()
	_, intercept := CheckSignatureDrift(c, info, "c2lnbmF0dXJl", 0, "msg_1")
	other := model.NewLogOther()
	AppendSignatureDriftAdminInfo(c, other)
	assert.False(t, intercept)
	assert.Less(t, time.Since(started), time.Second, "the response did not wait for Anthropic")
	assert.Contains(t, other.JSONString(), `"verdict":"pending"`)
	require.NoError(t, db.Create(&model.Log{Type: model.LogTypeConsume, RequestId: "req-notify-1", Other: other.JSONString()}).Error)

	release <- struct{}{}
	require.Eventually(t, func() bool {
		var stored model.Log
		return db.Where("request_id = ?", "req-notify-1").First(&stored).Error == nil &&
			strings.Contains(stored.Other, `"verdict":"forged"`) &&
			strings.Contains(stored.Other, `"signature_drift_flag":"flagged"`)
	}, 5*time.Second, 50*time.Millisecond, "the stored log gets the verdict when it arrives")
}
