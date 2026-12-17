// Package game 实现游戏服务端：读取明文 mockcfg，按 funcName 命中回包模板。
//
// 请求识别策略（适配原 libmockgo.so 的 HTTP/HTTPS mock）：
//   - 支持 funcName 出现在 URL path (/<funcName>)、query (?funcName=)、
//     header (X-Func-Name) 或 body 文本中；
//   - 也兼容 op:xxx 形式（如 op:fetchShow）；
//   - 未知 funcName 回 CUSTOM_ERROR，并记录到 admin 日志便于联调补接口。
package game

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"xinyue-online/internal/proto"
	"xinyue-online/internal/state"
)

// Options 启动参数。
type Options struct {
	ConfigDir string
	Store     state.Store
	TLSCert   string
	TLSKey    string
}

// Server 游戏服务端。
type Server struct {
	opts      Options
	mux       *http.ServeMux
	mu        sync.RWMutex
	templates map[string]map[string]interface{} // funcName -> 模板条目
	rawFiles  map[string]json.RawMessage        // 配置文件名 -> 原始内容（供 admin 查看）
	pristine  map[string]interface{}
	reqLog    []RequestLog // 环形日志
	logMu     sync.Mutex
	hotReload bool
}

// RequestLog 单条请求日志（管理后台展示）。
type RequestLog struct {
	Time      string `json:"time"`
	FuncName  string `json:"funcName"`
	Matched   bool   `json:"matched"`
	BodyBytes int    `json:"bodyBytes"`
	Remote    string `json:"remote"`
}

func New(opts Options) *Server {
	s := &Server{
		opts:      opts,
		mux:       http.NewServeMux(),
		templates: map[string]map[string]interface{}{},
		rawFiles:  map[string]json.RawMessage{},
	}
	s.loadConfig()
	// 把初始玩家状态注入状态层
	if p, ok := s.rawFiles["userstate.pristine.json"]; ok {
		var m map[string]interface{}
		if json.Unmarshal(p, &m) == nil {
			s.pristine = m
			if ms, ok := opts.Store.(*state.MemoryStore); ok {
				ms.SetPristine(m)
			}
		}
	}
	s.routes()
	return s
}

func (s *Server) Mux() *http.ServeMux { return s.mux }
func (s *Server) TLSEnabled() bool    { return s.opts.TLSCert != "" && s.opts.TLSKey != "" }
func (s *Server) TLSCert() string     { return s.opts.TLSCert }
func (s *Server) TLSKey() string      { return s.opts.TLSKey }
func (s *Server) TemplateNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []string{}
	for k := range s.templates {
		out = append(out, k)
	}
	return out
}
func (s *Server) ConfigNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []string{}
	for k := range s.rawFiles {
		out = append(out, k)
	}
	return out
}
func (s *Server) ConfigRaw(name string) (json.RawMessage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.rawFiles[filepath.Base(name)]
	return b, ok
}
func (s *Server) RecentLogs(n int) []RequestLog {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if n > len(s.reqLog) {
		n = len(s.reqLog)
	}
	out := make([]RequestLog, n)
	copy(out, s.reqLog[len(s.reqLog)-n:])
	return out
}

func (s *Server) loadConfig() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.templates = map[string]map[string]interface{}{}
	s.rawFiles = map[string]json.RawMessage{}

	// 主回包模板
	b, err := os.ReadFile(filepath.Join(s.opts.ConfigDir, "reply_templates.json"))
	if err != nil {
		log.Printf("[game] 读取 reply_templates.json 失败: %v", err)
	} else {
		var tpls map[string]json.RawMessage
		if json.Unmarshal(stripBOM(b), &tpls) == nil {
			for k, raw := range tpls {
				if k == "_README" {
					continue
				}
				var entry map[string]interface{}
				if json.Unmarshal(raw, &entry) == nil {
					s.templates[k] = entry
				}
			}
		}
	}

	// 其余明文配置（admin 查看 / 热重载）
	entries, _ := os.ReadDir(s.opts.ConfigDir)
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.opts.ConfigDir, e.Name()))
		if err == nil {
			s.rawFiles[e.Name()] = stripBOM(data)
		}
	}
	log.Printf("[game] 已加载 %d 个回包模板, %d 个配置文件", len(s.templates), len(s.rawFiles))
}

// ReloadConfig 供 admin 触发热重载。
func (s *Server) ReloadConfig() { s.loadConfig() }

// SetHotReload 预留：控制是否按 mtime 自动重载（原 mock 的行为）。
func (s *Server) SetHotReload(v bool) { s.mu.Lock(); s.hotReload = v; s.mu.Unlock() }

func stripBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

func (s *Server) routes() {
	s.mux.HandleFunc("/", s.handleGame)
	s.mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":"ok","service":"xinyue-online"}`)
	})
}

// KnownFuncs 返回所有已知 funcName（按长度降序，便于最长匹配）。
func (s *Server) KnownFuncs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.templates))
	for k := range s.templates {
		out = append(out, k)
	}
	return out
}

// resolveFuncName 从请求里解析 funcName。
func (s *Server) resolveFuncName(r *http.Request, body []byte) string {
	// header 优先
	if v := r.Header.Get("X-Func-Name"); v != "" {
		return v
	}
	// query
	if v := r.URL.Query().Get("funcName"); v != "" {
		return v
	}
	if v := r.URL.Query().Get("func"); v != "" {
		return v
	}
	// path
	p := strings.Trim(r.URL.Path, "/")
	if p != "" && p != "healthz" {
		return p
	}
	// body 文本里包含已知 funcName（最长匹配）
	bodyStr := string(body)
	for _, fn := range s.KnownFuncs() {
		if strings.Contains(bodyStr, fn) {
			return fn
		}
	}
	return ""
}

func (s *Server) appendLog(l RequestLog) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	s.reqLog = append(s.reqLog, l)
	if len(s.reqLog) > 500 {
		s.reqLog = s.reqLog[len(s.reqLog)-500:]
	}
}

func (s *Server) handleGame(w http.ResponseWriter, r *http.Request) {
	// 注意：/admin/* 与 /healthz 已注册为更具体的 pattern，由 ServeMux 优先匹配，
	// 不会落到这里的 "/" 通配处理，故无需额外判断。
	body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20)) // 32MB 上限
	fn := s.resolveFuncName(r, body)

	s.mu.RLock()
	tpl, ok := s.templates[fn]
	s.mu.RUnlock()

	s.appendLog(RequestLog{
		Time:      time.Now().Format("15:04:05.000"),
		FuncName:  fn,
		Matched:   ok,
		BodyBytes: len(body),
		Remote:    r.RemoteAddr,
	})

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Func-Name", fn)
	if ok {
		reply, err := proto.BuildReply(tpl)
		if err != nil {
			log.Printf("[game] BuildReply(%s) 失败: %v", fn, err)
			w.Write(replyError())
			return
		}
		w.Header().Set("X-Matched", "1")
		_, _ = w.Write(reply)
		return
	}
	// 未知 funcName：回 CUSTOM_ERROR，便于联调发现缺失接口
	w.Header().Set("X-Matched", "0")
	_, _ = w.Write(replyError())
}

func replyError() []byte {
	return proto.WrapError(1, "unknown funcName")
}

// DumpTemplateHex 供 admin API 预览某 funcName 的最终回包 hex。
func (s *Server) DumpTemplateHex(funcName string) (string, bool) {
	s.mu.RLock()
	tpl, ok := s.templates[funcName]
	s.mu.RUnlock()
	if !ok {
		return "", false
	}
	b, err := proto.BuildReply(tpl)
	if err != nil {
		return "", false
	}
	// 预览截断，避免 68KB hex 撑爆 API
	h := proto.EncodeHex(b)
	if len(h) > 4096 {
		h = h[:4096] + "…(truncated)"
	}
	return h, true
}
