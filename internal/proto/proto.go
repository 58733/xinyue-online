// Package proto 实现「新月同行」自定义protobuf外壳的编解码。
//
// 数据包外壳（来自 libmockgo.so 的 reply_templates.json / _README）：
//
//	回包外壳 = { tag1 = "RESP_OK" | "CUSTOM_ERROR", tag2 = 业务 pb bytes }
//	wire 编码示例：0a 07 52 45 53 50 5f 4f 4b 12 02 10 00
//	  -> field1(0a,len=7) = "RESP_OK" ; field2(12,len=2) = 10 00
//
// 业务 pb 的 paramsHex 也遵循标准 protobuf wire 格式，可原样透传。
// 因此服务端只需：按 funcName 查到 paramsHex -> 套上 RESP_OK 外壳 -> 回十六进制字节。
package proto

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// RespEnvelope 是解码后的回包外壳。
type RespEnvelope struct {
	Tag1 string // RESP_OK / CUSTOM_ERROR
	Tag2 []byte // 业务 pb
	Raw  []byte // 原始字节
}

// DecodeHex 把模板里的 hex 字符串转成字节（兼容大小写、可选 0x 前缀、空格）。
func DecodeHex(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "0x")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\n", "")
	if len(s)%2 != 0 {
		return nil, errors.New("hex 长度为奇数")
	}
	return hex.DecodeString(s)
}

// EncodeHex 转回 hex 字符串，供日志/API 展示。
func EncodeHex(b []byte) string { return hex.EncodeToString(b) }

// readVarint 读取 protobuf varint，返回 (值, 消耗的字节数)。
func readVarint(b []byte, off int) (uint64, int, error) {
	var x uint64
	var shift uint
	for i := 0; off+i < len(b) && i < 10; i++ {
		c := b[off+i]
		if c < 0x80 {
			x |= uint64(c) << shift
			return x, i + 1, nil
		}
		x |= uint64(c&0x7f) << shift
		shift += 7
	}
	return 0, 0, errors.New("varint 未终止")
}

// parseField 解析一个 protobuf 字段头，返回 (字段号, wireType, 头长度)。
func parseField(b []byte, off int) (num int, wire int, headerLen int, err error) {
	tag, n, err := readVarint(b, off)
	if err != nil {
		return 0, 0, 0, err
	}
	num = int(tag >> 3)
	wire = int(tag & 0x07)
	return num, wire, n, nil
}

// DecodeEnvelope 解析 RESP_OK/CUSTOM_ERROR 外壳。
func DecodeEnvelope(b []byte) (*RespEnvelope, error) {
	out := &RespEnvelope{Raw: b}
	off := 0
	for off < len(b) {
		num, wire, hlen, err := parseField(b, off)
		if err != nil {
			return nil, err
		}
		off += hlen
		switch wire {
		case 2: // length-delimited
			l, ln, err := readVarint(b, off)
			if err != nil {
				return nil, err
			}
			off += ln
			end := off + int(l)
			if end > len(b) {
				return nil, fmt.Errorf("field %d 长度越界", num)
			}
			payload := b[off:end]
			if num == 1 {
				out.Tag1 = string(payload)
			} else if num == 2 {
				out.Tag2 = payload
			}
			off = end
		case 0: // varint
			_, n, err := readVarint(b, off)
			if err != nil {
				return nil, err
			}
			off += n
		case 5: // fixed32
			off += 4
		case 1: // fixed64
			off += 8
		default:
			return nil, fmt.Errorf("不支持的 wireType=%d", wire)
		}
	}
	return out, nil
}

// PutVarint 写入 varint。
func PutVarint(dst []byte, x uint64) []byte {
	for x >= 0x80 {
		dst = append(dst, byte(x)|0x80)
		x >>= 7
	}
	return append(dst, byte(x))
}

// WrapResp 把业务 pb 套上 RESP_OK 外壳：{tag1="RESP_OK", tag2=params}。
func WrapResp(params []byte) []byte {
	out := []byte{}
	out = append(out, 0x0a, 0x07)
	out = append(out, []byte("RESP_OK")...)
	out = append(out, 0x12)
	out = PutVarint(out, uint64(len(params)))
	out = append(out, params...)
	return out
}

// WrapError 套上 CUSTOM_ERROR 外壳。
func WrapError(code int32, msg string) []byte {
	// tag2 = {code(field1 varint), msg(field2 string)}
	inner := []byte{}
	inner = PutVarint(inner, 0x08) // field1 varint
	inner = PutVarint(inner, uint64(code))
	inner = append(inner, 0x12) // field2 string
	inner = PutVarint(inner, uint64(len(msg)))
	inner = append(inner, []byte(msg)...)
	out := []byte{}
	out = append(out, 0x0a, 0x0d) // len("CUSTOM_ERROR")=13
	out = append(out, []byte("CUSTOM_ERROR")...)
	out = append(out, 0x12)
	out = PutVarint(out, uint64(len(inner)))
	out = append(out, inner...)
	return out
}

// BuildReply 依据模板条目生成最终回包字节。
// 规则（来自作者 _README）：
//  1. 配了完整 outerHex(长度>18 hex) -> 直接用它
//  2. 只配 paramsHex -> 自动组 RESP_OK + f2(paramsHex)
func BuildReply(tpl map[string]interface{}) ([]byte, error) {
	if outerHex, ok := tpl["outerHex"].(string); ok && len(outerHex) > 18 {
		return DecodeHex(outerHex)
	}
	if outer, ok := tpl["outer"].(map[string]interface{}); ok {
		if oh, ok := outer["outerHex"].(string); ok && len(oh) > 18 {
			return DecodeHex(oh)
		}
	}
	if paramsHex, ok := tpl["paramsHex"].(string); ok {
		params, err := DecodeHex(paramsHex)
		if err != nil {
			return nil, err
		}
		return WrapResp(params), nil
	}
	// 空回包：RESP_OK + 空 tag2
	return WrapResp(nil), nil
}
