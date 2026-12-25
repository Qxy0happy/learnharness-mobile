// Package msgs holds the shared message-ID and JSON encoding helpers so the
// agent, compaction and engine layers emit identically shaped ids and JSON.
package msgs

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"
)

// RandomHex returns nBytes random bytes as lowercase hex. Nil reader uses
// crypto/rand; failures fall back to zeros.
func RandomHex(nBytes int, r io.Reader) string {
	if r == nil {
		r = rand.Reader
	}
	buf := make([]byte, nBytes)
	if _, err := io.ReadFull(r, buf); err != nil {
		return strings.Repeat("0", nBytes*2)
	}
	return hex.EncodeToString(buf)
}

// MessageID mints a desktop-shaped message id: msg_<base36 millis>_<8 hex>.
// Empty randomHex draws fresh randomness.
func MessageID(now time.Time, randomHex string) string {
	ms := now.UnixMilli()
	if now.IsZero() {
		ms = time.Now().UnixMilli()
	}
	if randomHex == "" {
		randomHex = RandomHex(4, nil)
	}
	return "msg_" + strconv.FormatInt(ms, 36) + "_" + randomHex
}

// ID mints an id with the given prefix and shape: <prefix>_<base36 millis>_<hex>.
func ID(prefix string, now time.Time, randomHex string) string {
	ms := now.UnixMilli()
	if now.IsZero() {
		ms = time.Now().UnixMilli()
	}
	if randomHex == "" {
		randomHex = RandomHex(4, nil)
	}
	return prefix + "_" + strconv.FormatInt(ms, 36) + "_" + randomHex
}

// Marshal encodes JSON without HTML escaping (matching JS JSON.stringify,
// where "-->" stays literal) and without the trailing newline.
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Raw marshals v as JSON, falling back to null on an encoding failure.
func Raw(v any) json.RawMessage {
	b, err := Marshal(v)
	if err != nil {
		return json.RawMessage(`null`)
	}
	return b
}

// RawString marshals s as a JSON string, falling back to "" on failure.
func RawString(s string) json.RawMessage {
	b, err := Marshal(s)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return b
}

// RawArray marshals v as a JSON array, falling back to [] on failure.
func RawArray(v any) json.RawMessage {
	b, err := Marshal(v)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return b
}
