package asset

import (
	"encoding/hex"
	"encoding/json"
	"net/url"
)

func jsonUnmarshal(b []byte, v interface{}) error { return json.Unmarshal(b, v) }
func hexDecodeStd(s string) ([]byte, error)       { return hex.DecodeString(s) }
func queryEscape(s string) string                 { return url.QueryEscape(s) }

func stripBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}
