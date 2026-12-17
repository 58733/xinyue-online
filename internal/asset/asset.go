// Package asset 实现「资源分发服务端」——对应组件方案里 Go 后端那一行的职责：
//
//  1. 下发版本清单（manifest）：告诉客户端当前版本、YooAsset 清单文件在哪、有哪些 Tag
//  2. 生成短时效签名下载 URL：大文件本体放 R2/对象存储，服务端只签 URL，绝不托管资源包
//  3. 按 Tag 返回「下一步该下什么」：调度器，不写下载队列、不做文件校验（那是 YooAsset 的活）
//
// 严格边界（不要让它做的事）：
//   - 不代理/托管大文件本体（没有把 .bundle 从 R2 拉回服务端再转发的逻辑）
//   - 不下发明文密钥到客户端源码；AES key 只在服务端，经鉴权接口运行时获取
//   - 不实现断点续传/依赖解析/下载队列（YooAsset + OkDownload 负责）
package asset

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PackageFile 是单个资源包元数据。path 是对象存储里的 key，不是本地文件。
type PackageFile struct {
	Path string `json:"path"` // R2/S3 object key，如 bundles/android/1.5.300/base/xxx.bundle
	Size int64  `json:"size"`
	Hash string `json:"hash"` // sha256，供 YooAsset 做文件校验（校验在客户端做）
	Tag  string `json:"tag"`
}

// VersionInfo 一个版本的资源描述。
type VersionInfo struct {
	Version      string                   `json:"version"`
	ManifestPath string                   `json:"manifestPath"` // YooAsset PackageManifest 的 object key
	ManifestHash string                   `json:"manifestHash"`
	Tags         []string                 `json:"tags"`
	Packages     map[string][]PackageFile `json:"packages"` // tag -> 资源包列表
}

// ChannelInfo 一个渠道（android/ios/pc）的版本线。
type ChannelInfo struct {
	Latest   string                  `json:"latest"`
	Versions map[string]*VersionInfo `json:"versions"`
}

// Index 是从 versions.json 加载的元数据索引（很小，只是描述，不含资源本体）。
type Index struct {
	Channels map[string]*ChannelInfo `json:"channels"`
}

// r2Config 对象存储签名配置（S3-compatible，R2 直接可用）。
type r2Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
}

// Service 资源分发服务。
type Service struct {
	mu         sync.RWMutex
	index      Index
	configDir  string
	signSecret []byte        // 自有签名密钥（短时效 URL）
	cdnBase    string        // 对象存储公网域名，如 https://cdn.example.com
	aesKey     []byte        // 资源包 AES 密钥（服务端持有，运行时下发，不进源码）
	apiToken   string        // /asset/* 鉴权 token
	ttl        time.Duration // 签名 URL 有效期
	r2         *r2Config
}

// Options 启动参数。
type Options struct {
	ConfigDir  string
	SignSecret string
	CDNAndBase string
	AESKeyHex  string
	APIToken   string
	TTL        time.Duration
	R2Endpoint string
	R2Bucket   string
	R2Region   string
	R2Access   string
	R2Secret   string
}

func New(opts Options) *Service {
	if opts.TTL <= 0 {
		opts.TTL = 15 * time.Minute
	}
	s := &Service{
		configDir:  opts.ConfigDir,
		signSecret: []byte(opts.SignSecret),
		cdnBase:    strings.TrimRight(opts.CDNAndBase, "/"),
		apiToken:   opts.APIToken,
		ttl:        opts.TTL,
	}
	if len(s.signSecret) == 0 {
		s.signSecret = []byte("dev-only-insecure-secret-change-me")
		fmt.Fprintln(os.Stderr, "[asset] WARN: ASSET_SIGN_SECRET 未设置，使用开发密钥（生产必须替换）")
	}
	if k, err := hexDecode(opts.AESKeyHex); err == nil && len(k) >= 16 {
		s.aesKey = k
	}
	if opts.R2Endpoint != "" && opts.R2Bucket != "" && opts.R2Access != "" && opts.R2Secret != "" {
		s.r2 = &r2Config{
			Endpoint:  strings.TrimRight(opts.R2Endpoint, "/"),
			Bucket:    opts.R2Bucket,
			Region:    defaultStr(opts.R2Region, "auto"),
			AccessKey: opts.R2Access,
			SecretKey: opts.R2Secret,
		}
	}
	s.loadIndex()
	return s
}

func defaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func (s *Service) loadIndex() {
	b, err := os.ReadFile(filepath.Join(s.configDir, "versions.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "[asset] 读取 versions.json 失败: %v\n", err)
		return
	}
	var idx Index
	if err := jsonUnmarshal(stripBOM(b), &idx); err != nil {
		fmt.Fprintf(os.Stderr, "[asset] 解析 versions.json 失败: %v\n", err)
		return
	}
	s.mu.Lock()
	s.index = idx
	s.mu.Unlock()
	fmt.Printf("[asset] 已加载 %d 个渠道\n", len(idx.Channels))
}

// ReloadIndex 供管理后台热更新版本清单。
func (s *Service) ReloadIndex() { s.loadIndex() }

// ---- 签名 URL（自有 HMAC 模式）----

// SignURL 生成短时效签名 URL。签名覆盖 path+expiry+tag，防止篡改与越权下载。
func (s *Service) SignURL(objectPath, tag string) string {
	expiry := time.Now().Add(s.ttl).Unix()
	mac := hmac.New(sha256.New, s.signSecret)
	fmt.Fprintf(mac, "%s|%d|%s", objectPath, expiry, tag)
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	q := fmt.Sprintf("e=%d&tag=%s&s=%s", expiry, urlQueryEscape(tag), urlQueryEscape(sig))
	if s.cdnBase != "" {
		return s.cdnBase + "/" + strings.TrimLeft(objectPath, "/") + "?" + q
	}
	return "asset://" + strings.TrimLeft(objectPath, "/") + "?" + q
}

// VerifyURL 校验签名（可选，给网关/对象存储 Lambda@Edge 用）。
func (s *Service) VerifyURL(objectPath, tag, sig string, expiry int64) bool {
	if time.Now().Unix() > expiry {
		return false
	}
	mac := hmac.New(sha256.New, s.signSecret)
	fmt.Fprintf(mac, "%s|%d|%s", objectPath, expiry, tag)
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(sig))
}

// ---- S3/R2 Presign (AWS Signature V4) ----

// PresignR2 生成 R2/S3 兼容的预签名 GET URL（标准 SigV4）。
// 大文件直连对象存储，服务端不转发字节。
func (s *Service) PresignR2(objectKey string) (string, error) {
	if s.r2 == nil {
		return "", errors.New("R2 未配置（R2_ENDPOINT/BUCKET/ACCOUNT/SECRET）")
	}
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	key := strings.TrimLeft(objectKey, "/")

	host := s.r2.Endpoint
	// endpoint 可能已带 bucket 或为自定义域，这里用 virtual-host 风格
	canonicalURI := "/" + key
	credentialScope := dateStamp + "/" + s.r2.Region + "/s3/aws4_request"

	qs := []string{
		"X-Amz-Algorithm=AWS4-HMAC-SHA256",
		"X-Amz-Credential=" + urlQueryEscape(s.r2.AccessKey+"/"+credentialScope),
		"X-Amz-Date=" + amzDate,
		"X-Amz-Expires=" + strconv.FormatInt(int64(s.ttl.Seconds()), 10),
		"X-Amz-SignedHeaders=host",
	}
	sort.Strings(qs)
	canonicalQuery := strings.Join(qs, "&")
	canonicalRequest := "GET\n" + canonicalURI + "\n" + canonicalQuery + "\nhost:" + host + "\n\nhost\nUNSIGNED-PAYLOAD"
	hashCR := sha256Hex([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + credentialScope + "\n" + hashCR

	kDate := hmacSHA256([]byte("AWS4"+s.r2.SecretKey), dateStamp)
	kRegion := hmacSHA256(kDate, s.r2.Region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hexEncode(hmacSHA256(kSigning, stringToSign))

	return host + canonicalURI + "?" + canonicalQuery + "&X-Amz-Signature=" + signature, nil
}

// ---- 调度查询 ----

// GetVersion 取某渠道版本（为空则取 latest）。
func (s *Service) GetVersion(channel, version string) (*VersionInfo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ch, ok := s.index.Channels[channel]
	if !ok {
		return nil, false
	}
	if version == "" {
		version = ch.Latest
	}
	v, ok := ch.Versions[version]
	return v, ok
}

// NextBatch 按 Tag 返回下一步该下什么：过滤掉客户端已完成的 hash，只返回待下载包的签名 URL。
// 不维护会话状态、不写下载队列——纯粹无状态调度，YooAsset 自行按顺序消费。
func (s *Service) NextBatch(channel, version, tag string, done []string) ([]SignedPackage, bool, bool) {
	v, ok := s.GetVersion(channel, version)
	if !ok {
		return nil, false, false
	}
	files, ok := v.Packages[tag]
	if !ok {
		return nil, false, false
	}
	doneSet := map[string]bool{}
	for _, h := range done {
		doneSet[h] = true
	}

	out := []SignedPackage{}
	for _, f := range files {
		if doneSet[f.Hash] {
			continue
		}
		url := s.signForObject(f.Path, tag)
		out = append(out, SignedPackage{Path: f.Path, Size: f.Size, Hash: f.Hash, Tag: f.Tag, URL: url})
	}
	return out, true, len(out) == 0
}

// signForObject 优先用 R2 Presign（若配置），否则用自有 HMAC 签名。
func (s *Service) signForObject(path, tag string) string {
	if s.r2 != nil {
		if u, err := s.PresignR2(path); err == nil {
			return u
		}
	}
	return s.SignURL(path, tag)
}

// SignedPackage 下发给客户端的一个待下载包（含签名 URL）。
type SignedPackage struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Hash string `json:"hash"`
	Tag  string `json:"tag"`
	URL  string `json:"url"` // 短时效签名 URL
}

// AESKeyHex 返回运行时 AES 密钥（十六进制）。由 API 层鉴权后下发，不写入任何客户端源码。
func (s *Service) AESKeyHex() (string, bool) {
	if len(s.aesKey) == 0 {
		return "", false
	}
	return hexEncode(s.aesKey), true
}

// Channels 返回渠道概览（管理后台用）。
func (s *Service) Channels() map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]interface{}{}
	for name, ch := range s.index.Channels {
		out[name] = map[string]interface{}{"latest": ch.Latest, "versionCount": len(ch.Versions)}
	}
	return out
}

// ---- 小工具（避免引入第三方依赖）----

func sha256Hex(b []byte) string { sum := sha256.Sum256(b); return hexEncode(sum[:]) }
func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}
func hexEncode(b []byte) string {
	const h = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = h[c>>4]
		out[i*2+1] = h[c&15]
	}
	return string(out)
}
func hexDecode(s string) ([]byte, error) { return hexDecodeStd(strings.TrimPrefix(s, "0x")) }
func urlQueryEscape(s string) string     { return queryEscape(s) }
