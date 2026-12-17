package asset

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Register 把资源分发接口挂到 mux。
//
// 读接口（manifest/next/channels）面向游戏客户端：只返回元数据 + 短时效签名 URL，
// 不含任何资源本体、不含明文密钥。
// 管理接口（key/reload）强制 token 鉴权：AES 密钥只在运行时鉴权后下发，绝不进客户端源码。
func Register(mux *http.ServeMux, s *Service) {
	mux.HandleFunc("/asset/manifest", jsonWrap(s.manifest))
	mux.HandleFunc("/asset/next", jsonWrap(s.next))
	mux.HandleFunc("/asset/channels", jsonWrap(s.channels))
	mux.HandleFunc("/asset/key", jsonWrap(s.key))
	mux.HandleFunc("/asset/reload", jsonWrap(s.reload))
	mux.HandleFunc("/asset", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]interface{}{
			"service": "xinyue-asset",
			"endpoints": []string{
				"/asset/manifest?channel=&version=",
				"/asset/next?channel=&version=&tag=&done=h1,h2",
				"/asset/channels",
				"/asset/key   [auth]",
				"/asset/reload [auth]",
			},
			"boundary": "服务端只签URL+下发清单，不托管大文件、不下发硬编码密钥、不做下载队列",
		})
	})
}

type jsonHandler func(w http.ResponseWriter, r *http.Request)

func jsonWrap(h jsonHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v interface{}) { _ = json.NewEncoder(w).Encode(v) }

// manifest 下发版本清单：YooAsset 清单文件的签名 URL + 版本 + Tag 列表。
func (s *Service) manifest(w http.ResponseWriter, r *http.Request) {
	ch := r.URL.Query().Get("channel")
	ver := r.URL.Query().Get("version")
	if ch == "" {
		ch = "android"
	}
	v, ok := s.GetVersion(ch, ver)
	if !ok {
		http.Error(w, `{"error":"version not found"}`, http.StatusNotFound)
		return
	}
	tags := append([]string{}, v.Tags...)
	writeJSON(w, map[string]interface{}{
		"channel":      ch,
		"version":      v.Version,
		"manifestUrl":  s.signForObject(v.ManifestPath, "manifest"),
		"manifestHash": v.ManifestHash,
		"tags":         tags,
		"note":         "客户端用 YooAsset 解析 manifestUrl 得到清单与依赖；下载/校验/断点续传由 YooAsset 负责",
	})
}

// next 按 Tag 返回下一步该下什么（无状态调度）。
func (s *Service) next(w http.ResponseWriter, r *http.Request) {
	ch := r.URL.Query().Get("channel")
	ver := r.URL.Query().Get("version")
	tag := r.URL.Query().Get("tag")
	doneStr := r.URL.Query().Get("done")
	if ch == "" {
		ch = "android"
	}
	if tag == "" {
		http.Error(w, `{"error":"tag required"}`, http.StatusBadRequest)
		return
	}
	var done []string
	for _, h := range strings.Split(doneStr, ",") {
		if h = strings.TrimSpace(h); h != "" {
			done = append(done, h)
		}
	}
	pkgs, ok, allDone := s.NextBatch(ch, ver, tag, done)
	if !ok {
		http.Error(w, `{"error":"tag or version not found"}`, http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]interface{}{
		"channel":  ch,
		"tag":      tag,
		"allDone":  allDone,
		"count":    len(pkgs),
		"packages": pkgs,
		"note":     "客户端按此列表用 YooAsset 下载队列消费；hash 用于客户端侧文件校验",
	})
}

// channels 渠道概览（管理后台用）。
func (s *Service) channels(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]interface{}{"channels": s.Channels()})
}

// key 鉴权后运行时下发 AES 密钥（不硬编码在客户端）。
func (s *Service) key(w http.ResponseWriter, r *http.Request) {
	if !s.authOK(r) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	key, ok := s.AESKeyHex()
	if !ok {
		http.Error(w, `{"error":"AES key not configured"}`, http.StatusNotFound)
		return
	}
	// 生产建议：改为用会话公钥加密后下发 / 或改成 KMS 信封加密，避免密钥以明文出现在网络。
	writeJSON(w, map[string]interface{}{
		"alg":  "AES-256-GCM",
		"key":  key,
		"note": "运行时获取，禁止写入客户端源码/配置；生产应换 KMS 信封加密",
	})
}

// reload 鉴权后热更新版本清单。
func (s *Service) reload(w http.ResponseWriter, r *http.Request) {
	if !s.authOK(r) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	s.ReloadIndex()
	fmt.Fprint(w, `{"status":"ok","message":"asset index reloaded"}`)
}

func (s *Service) authOK(r *http.Request) bool {
	if s.apiToken == "" {
		return true
	} // 未配置 token 时开发环境放行
	return r.Header.Get("X-Asset-Token") == s.apiToken || r.URL.Query().Get("token") == s.apiToken
}
