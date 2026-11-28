package sigdrift

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixtureSignature was built with the layout read by probe_thinking_signature.py;
// that script decodes it as model claude-opus-5, identity uuid, and
// f21 = 2025-11-25 14:31:13 UTC.
const fixtureSignature = "EmIKPggDMg1jbGF1ZGUtb3B1cy01WiQxMjM0NTY3OC0xMjM0LTEyMzQtMTIzNC0xMjM0NTY3ODkwMTKoAbH7lskGKiAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="

func varint(n uint64) []byte {
	var out []byte
	for {
		b := byte(n & 0x7f)
		n >>= 7
		if n == 0 {
			return append(out, b)
		}
		out = append(out, b|0x80)
	}
}

func bytesField(number uint64, payload []byte) []byte {
	out := varint(number<<3 | 2)
	out = append(out, varint(uint64(len(payload)))...)
	return append(out, payload...)
}

func varintField(number, value uint64) []byte {
	return append(varint(number<<3), varint(value)...)
}

func signatureWithHeader(header []byte) string {
	envelope := bytesField(1, header)
	return base64.StdEncoding.EncodeToString(bytesField(2, envelope))
}

func TestDecodeMatchesProbeScript(t *testing.T) {
	header, err := Decode(fixtureSignature)
	require.NoError(t, err)
	assert.Equal(t, time.Date(2025, 11, 25, 14, 31, 13, 0, time.UTC), header.IssuedAt)
	assert.Equal(t, "claude-opus-5", header.Model)
	assert.Equal(t, "12345678-1234-1234-1234-123456789012", header.Identity)
	assert.Equal(t, uint64(3), header.Version)
	assert.False(t, header.HasPlatform)

	// Missing padding is accepted like Python's lenient decoder.
	unpadded, err := Decode(fixtureSignature[:len(fixtureSignature)-2])
	require.NoError(t, err)
	assert.Equal(t, header.IssuedAt, unpadded.IssuedAt)
}

func TestDecodeFailures(t *testing.T) {
	bedrockWithoutTime := signatureWithHeader(append(varintField(1, 2), varintField(2, 1)...))
	for _, tc := range []struct {
		name      string
		signature string
		want      error
	}{
		{name: "not base64", signature: "%%%", want: ErrBase64},
		{name: "not protobuf", signature: base64.StdEncoding.EncodeToString([]byte{0xff, 0xff}), want: ErrNotProtobuf},
		{name: "no envelope", signature: base64.StdEncoding.EncodeToString(bytesField(3, []byte("x"))), want: ErrNoEnvelope},
		{name: "no header", signature: base64.StdEncoding.EncodeToString(bytesField(2, bytesField(5, []byte("x")))), want: ErrNoHeader},
		{name: "no issued-at", signature: bedrockWithoutTime, want: ErrNoIssuedAt},
		{name: "issued-at in milliseconds", signature: signatureWithHeader(varintField(21, 1764081073000)), want: ErrIssuedAtBounds},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(tc.signature)
			assert.ErrorIs(t, err, tc.want)
		})
	}
	header, _ := Decode(bedrockWithoutTime)
	assert.True(t, header.HasPlatform)
	assert.Equal(t, uint64(1), header.Platform)
}

func TestRequestIDTime(t *testing.T) {
	got, ok := RequestIDTime("20261125143110335558362826" + "8d9d6CTh")
	require.True(t, ok)
	assert.Equal(t, time.Date(2026, 11, 25, 14, 31, 10, 335558362, time.UTC), got)

	for _, id := range []string{"", "2026112514311033555", "2026112514311033555836x", "abcdefghijklmnopqrstuvwxyz"} {
		_, ok := RequestIDTime(id)
		assert.False(t, ok, id)
	}
}

func TestThresholdsExceeded(t *testing.T) {
	base := time.Date(2026, 11, 25, 14, 31, 10, 500_000_000, time.UTC)
	checked := base.Add(30 * time.Second)
	limits := Thresholds{MaxEarlySeconds: 120, MaxLateSeconds: 60}
	for _, tc := range []struct {
		name      string
		issuedAt  time.Time
		exceeded  bool
		direction string
	}{
		{name: "within the attempt", issuedAt: base.Add(10 * time.Second)},
		{name: "truncated second before base", issuedAt: base.Truncate(time.Second)},
		{name: "early at the limit", issuedAt: base.Add(-120 * time.Second)},
		{name: "early past the limit", issuedAt: base.Add(-122 * time.Second), exceeded: true, direction: "early"},
		{name: "late at the limit", issuedAt: checked.Add(60 * time.Second)},
		{name: "late past the limit", issuedAt: checked.Add(62 * time.Second), exceeded: true, direction: "late"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exceeded, direction := limits.Exceeded(tc.issuedAt, base, checked)
			assert.Equal(t, tc.exceeded, exceeded)
			assert.Equal(t, tc.direction, direction)
		})
	}

	// Zero leaves that side unlimited.
	unlimited := Thresholds{}
	exceeded, _ := unlimited.Exceeded(base.Add(-30*24*time.Hour), base, checked)
	assert.False(t, exceeded)
	exceeded, _ = unlimited.Exceeded(checked.Add(30*24*time.Hour), base, checked)
	assert.False(t, exceeded)
	exceeded, direction := Thresholds{MaxEarlySeconds: 0, MaxLateSeconds: 60}.Exceeded(checked.Add(62*time.Second), base, checked)
	assert.True(t, exceeded)
	assert.Equal(t, "late", direction)
}
