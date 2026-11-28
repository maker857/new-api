// Package sigdrift decodes the issue time carried in Claude thinking
// signatures and measures how far it drifts from the gateway's own clock.
//
// Signature layout (base64, protobuf):
//
//	top-level field 2 (bytes)  = envelope
//	  envelope field 1 (bytes) = header
//	    header field 1  varint  header version
//	    header field 2  varint  platform (1 = Bedrock, absent = first party)
//	    header field 6  bytes   model or code name
//	    header field 8  bytes   marker
//	    header field 11 bytes   identity (workspace uuid / AWS account)
//	    header field 21 varint  issued-at, Unix seconds UTC
package sigdrift

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

var (
	ErrBase64         = errors.New("signature is not valid base64")
	ErrNotProtobuf    = errors.New("signature is not a protobuf message")
	ErrNoEnvelope     = errors.New("signature has no envelope (field 2)")
	ErrNoHeader       = errors.New("signature envelope has no header (field 1)")
	ErrHeaderInvalid  = errors.New("signature header is not a protobuf message")
	ErrNoIssuedAt     = errors.New("signature header has no issued-at (field 21)")
	ErrIssuedAtBounds = errors.New("signature issued-at is out of range")
)

// Header is the decoded signature header. IssuedAt is zero when absent.
type Header struct {
	Version     uint64
	HasPlatform bool
	Platform    uint64
	Model       string
	Marker      string
	Identity    string
	IssuedAt    time.Time
}

type field struct {
	number int
	wire   int
	bytes  []byte
	varint uint64
}

func readVarint(b []byte, i int) (uint64, int, bool) {
	var value uint64
	for shift := uint(0); i < len(b); shift += 7 {
		if shift > 63 {
			return 0, i, false
		}
		c := b[i]
		i++
		value |= uint64(c&0x7f) << shift
		if c&0x80 == 0 {
			return value, i, true
		}
	}
	return 0, i, false
}

func parseFields(b []byte) ([]field, bool) {
	var out []field
	i := 0
	for i < len(b) {
		tag, next, ok := readVarint(b, i)
		if !ok {
			return nil, false
		}
		i = next
		number, wire := int(tag>>3), int(tag&7)
		if number == 0 {
			return nil, false
		}
		switch wire {
		case 0:
			value, next, ok := readVarint(b, i)
			if !ok {
				return nil, false
			}
			i = next
			out = append(out, field{number: number, wire: wire, varint: value})
		case 1, 5:
			size := 8
			if wire == 5 {
				size = 4
			}
			if i+size > len(b) {
				return nil, false
			}
			out = append(out, field{number: number, wire: wire, bytes: b[i : i+size]})
			i += size
		case 2:
			size, next, ok := readVarint(b, i)
			if !ok || size > uint64(len(b)-next) {
				return nil, false
			}
			i = next
			out = append(out, field{number: number, wire: wire, bytes: b[i : i+int(size)]})
			i += int(size)
		default:
			return nil, false
		}
	}
	return out, true
}

func firstBytes(fields []field, number int) []byte {
	for _, f := range fields {
		if f.number == number && f.wire == 2 && len(f.bytes) > 0 {
			return f.bytes
		}
	}
	return nil
}

func printable(b []byte) string {
	if len(b) == 0 || len(b) > 128 {
		return ""
	}
	for _, c := range b {
		if c < 32 || c >= 127 {
			return ""
		}
	}
	return string(b)
}

func decodeBase64(sig string) ([]byte, error) {
	sig = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, sig)
	if raw, err := base64.StdEncoding.DecodeString(sig); err == nil {
		return raw, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(sig, "="))
	if err != nil {
		return nil, ErrBase64
	}
	return raw, nil
}

// Decode parses a thinking signature. A header without field 21 decodes
// successfully but returns ErrNoIssuedAt together with the header.
func Decode(sig string) (Header, error) {
	var header Header
	raw, err := decodeBase64(sig)
	if err != nil {
		return header, err
	}
	top, ok := parseFields(raw)
	if !ok {
		return header, ErrNotProtobuf
	}
	envelope := firstBytes(top, 2)
	if envelope == nil {
		return header, ErrNoEnvelope
	}
	inner, _ := parseFields(envelope)
	headerBytes := firstBytes(inner, 1)
	if headerBytes == nil {
		return header, ErrNoHeader
	}
	fields, ok := parseFields(headerBytes)
	if !ok {
		return header, ErrHeaderInvalid
	}
	var issuedAt uint64
	hasIssuedAt := false
	for _, f := range fields {
		switch {
		case f.number == 1 && f.wire == 0:
			header.Version = f.varint
		case f.number == 2 && f.wire == 0:
			header.HasPlatform, header.Platform = true, f.varint
		case f.number == 6 && f.wire == 2:
			header.Model = printable(f.bytes)
		case f.number == 8 && f.wire == 2:
			header.Marker = printable(f.bytes)
		case f.number == 11 && f.wire == 2:
			header.Identity = printable(f.bytes)
		case f.number == 21 && f.wire == 0:
			issuedAt, hasIssuedAt = f.varint, true
		}
	}
	if !hasIssuedAt {
		return header, ErrNoIssuedAt
	}
	// Reject values that cannot be a real Unix time in seconds (before 2000 or
	// after 2200) rather than reporting a meaningless drift.
	if issuedAt < 946684800 || issuedAt > 7258118400 {
		return header, ErrIssuedAtBounds
	}
	header.IssuedAt = time.Unix(int64(issuedAt), 0).UTC()
	return header, nil
}

// RequestIDTime reads the receive time encoded at the start of a new-api
// request id: UTC yyyyMMddHHmmss followed by nine nanosecond digits.
func RequestIDTime(requestID string) (time.Time, bool) {
	if len(requestID) < 23 {
		return time.Time{}, false
	}
	seconds, err := time.ParseInLocation("20060102150405", requestID[:14], time.UTC)
	if err != nil {
		return time.Time{}, false
	}
	var nanos int64
	for _, c := range requestID[14:23] {
		if c < '0' || c > '9' {
			return time.Time{}, false
		}
		nanos = nanos*10 + int64(c-'0')
	}
	return seconds.Add(time.Duration(nanos)), true
}

// Thresholds are the allowed drift on each side, in seconds. Zero means that
// side is not limited.
type Thresholds struct {
	MaxEarlySeconds int
	MaxLateSeconds  int
}

// roundingTolerance absorbs the issued-at value being truncated to whole seconds.
const roundingTolerance = time.Second

// Exceeded reports whether a signature issued at issuedAt is acceptable for a
// response whose base time is base and that was checked at checkedAt. The
// signature must not be older than base by more than MaxEarlySeconds and must
// not be newer than checkedAt by more than MaxLateSeconds.
func (t Thresholds) Exceeded(issuedAt, base, checkedAt time.Time) (exceeded bool, direction string) {
	if t.MaxEarlySeconds > 0 && issuedAt.Before(base.Add(-time.Duration(t.MaxEarlySeconds)*time.Second-roundingTolerance)) {
		return true, "early"
	}
	if t.MaxLateSeconds > 0 && issuedAt.After(checkedAt.Add(time.Duration(t.MaxLateSeconds)*time.Second+roundingTolerance)) {
		return true, "late"
	}
	return false, ""
}
