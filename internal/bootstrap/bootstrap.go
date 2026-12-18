// Package bootstrap 实现「免重装热接入」的启动引导配置。
//
// 设计目标（对应用户需求）：
//   - APK 里只写死一个稳定的引导域名，其余地址/开关全部由服务端下发；
//   - 管理后台改 runtime.json（或 POST /admin/bootstrap）后，客户端下次启动即生效，
//     无需卸载重装 APK；
//   - 地址支持 {ORIGIN}/{HOST}/{SCHEME} 占位符，服务端按本次请求的来源自动填充，
//     这样换域名/换服务器（如从 Railway 迁到自有服务器）也不用改客户端。
//
// 下发的 Features 含「全活动开启」「跳过新手教程」两个开关，
// 客户端据此在拉起内核时用 intent extra 传递（内核不认则忽略，安全降级）。
package bootstrap

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Features 功能开关，由管理后台控制，客户端消费。
type Features struct {
	AllActivitiesOpen bool `json:"all_activities_open"`
	SkipTutorial      bool `json:"skip_tutorial"`
}

// ServerDef 一个可选择的游戏区服定义（下发给客户端选服界面）。
type ServerDef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Capacity int    `json:"capacity"` // 人数上限
	Status   string `json:"status"`   // open / full / maintenance
}

// Config 是下发给客户端的运行时配置。
type Config struct {
	SchemaVersion int      `json:"schema_version"`
	ServerBase    string   `json:"server_base"`
	AssetCdnBase  string   `json:"asset_cdn_base"`
	AdminBase     string   `json:"admin_base"`
	GamePackage   string      `json:"game_package"`
	AssetTags     []string    `json:"asset_tags"`
	Servers       []ServerDef `json:"servers"`
	Features      Features    `json:"features"`
	Notice        string   `json:"notice"`
	Maintenance   bool     `json:"maintenance"`
	MaintenanceNote string `json:"maintenance_note"`
	ForceUpdate   bool     `json:"force_update"`
	MinVersion    string   `json:"min_version"`
	UpdateURL     string   `json:"update_url"`
	TTLSec        int      `json:"ttl_sec"`
	UpdatedAt     string   `json:"updated_at"`
}

// Service 持有配置、文件位置与鉴权 token。
type Service struct {
	mu      sync.RWMutex
	path    string
	adminToken string
	cfg     Config
}

// New 加载配置。
//   - path: 可写的运行时配置（建议指向挂载的 DATA_DIR，后台改动可持久化）；
//   - seed: 镜像内的初始配置（config/bootstrap/runtime.json）。path 不存在时用 seed 初始化。
//   - adminToken: 为空时开发放行，生产必须设置 ADMIN_TOKEN。
func New(path, seed, adminToken string) *Service {
	s := &Service{path: path, adminToken: adminToken}
	if _, err := os.Stat(path); os.IsNotExist(err) && seed != "" {
		if b, e := os.ReadFile(seed); e == nil {
			_ = os.MkdirAll(filepath.Dir(path), 0o755)
			_ = os.WriteFile(path, b, 0o644)
		}
	}
	if err := s.load(); err != nil {
		fmt.Fprintf(os.Stderr, "[bootstrap] 加载 %s 失败: %v（使用内置默认）\n", path, err)
		s.cfg = defaultConfig()
	}
	return s
}

func defaultConfig() Config {
	return Config{
		SchemaVersion: 1,
		ServerBase:    "{ORIGIN}",
		AssetCdnBase:  "{ORIGIN}/assets",
		AdminBase:     "{ORIGIN}/admin",
		GamePackage:   "com.firewick.p42offline",
		AssetTags:     []string{"base", "ui", "character", "story", "audio"},
		Servers:       defaultServers(),
		Features:      Features{AllActivitiesOpen: true, SkipTutorial: true},
		Notice:        "欢迎回到新月同行。",
		MinVersion:    "1.5.300-1",
		TTLSec:        300,
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
}

func defaultServers() []ServerDef {
	return []ServerDef{
		{ID: "s1", Name: "新月一区 · 初鸣", Capacity: 500, Status: "open"},
		{ID: "s2", Name: "新月二区 · 潮涌", Capacity: 500, Status: "open"},
		{ID: "s3", Name: "新月三区 · 长明", Capacity: 500, Status: "open"},
	}
}

func (s *Service) load() error {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = c
	s.mu.Unlock()
	return nil
}

// Raw 返回未经占位符替换的原始配置（管理后台查看/编辑用）。
func (s *Service) Raw() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// originFrom 依据请求推导 {SCHEME}://{HOST}。兼容 Railway/Nginx 的 X-Forwarded-*。
func originFrom(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if xf := r.Header.Get("X-Forwarded-Proto"); xf != "" {
		scheme = strings.Split(xf, ",")[0]
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	return scheme + "://" + host
}

func resolvePlaceholders(in, origin string) string {
	host := origin
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	scheme := "https"
	if i := strings.Index(origin, "://"); i >= 0 {
		scheme = origin[:i]
	}
	out := strings.ReplaceAll(in, "{ORIGIN}", origin)
	out = strings.ReplaceAll(out, "{HOST}", host)
	out = strings.ReplaceAll(out, "{SCHEME}", scheme)
	return out
}

// resolved 返回按本次请求来源替换占位符后的配置（客户端消费）。
func (s *Service) resolved(r *http.Request) Config {
	c := s.Raw()
	origin := originFrom(r)
	c.ServerBase = resolvePlaceholders(c.ServerBase, origin)
	c.AssetCdnBase = resolvePlaceholders(c.AssetCdnBase, origin)
	c.AdminBase = resolvePlaceholders(c.AdminBase, origin)
	c.UpdateURL = resolvePlaceholders(c.UpdateURL, origin)
	return c
}

// Register 把引导与管理接口挂到 mux。
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("/bootstrap", s.handleBootstrap)
	mux.HandleFunc("/admin/bootstrap", s.handleAdminBootstrap)
	mux.HandleFunc("/admin/bootstrap/reload", s.handleReload)
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// GET /bootstrap —— 客户端启动拉取（公开，无鉴权）。
func (s *Service) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status": "ok",
		"config": s.resolved(r),
	})
}

func (s *Service) authOK(r *http.Request) bool {
	if s.adminToken == "" {
		return true // 未配置 token 时开发放行（生产必须设置 ADMIN_TOKEN）
	}
	return r.Header.Get("X-Admin-Token") == s.adminToken || r.URL.Query().Get("token") == s.adminToken
}

// GET /admin/bootstrap —— 查看原始配置；POST —— 合并更新并落盘（热生效）。
func (s *Service) handleAdminBootstrap(w http.ResponseWriter, r *http.Request) {
	if !s.authOK(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]interface{}{"status": "ok", "config": s.Raw()})
	case http.MethodPost, http.MethodPut:
		var patch map[string]interface{}
		dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
		if err := dec.Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		merged, err := s.merge(patch)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := s.persist(merged); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "persist failed: " + err.Error()})
			return
		}
		s.mu.Lock()
		s.cfg = merged
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]interface{}{"status": "ok", "message": "bootstrap config updated (hot)", "config": merged})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// merge 用 patch 的键覆盖当前配置（只接受已知字段），避免误写脏数据。
func (s *Service) merge(patch map[string]interface{}) (Config, error) {
	cur := s.Raw()
	b, _ := json.Marshal(cur)
	var base map[string]interface{}
	_ = json.Unmarshal(b, &base)

	allowed := map[string]bool{
		"server_base": true, "asset_cdn_base": true, "admin_base": true,
		"game_package": true, "asset_tags": true, "servers": true, "notice": true,
		"maintenance": true, "maintenance_note": true, "force_update": true,
		"min_version": true, "update_url": true, "ttl_sec": true,
	}
	for k, v := range patch {
		if k == "features" {
			fm, ok := v.(map[string]interface{})
			if !ok {
				return cur, fmt.Errorf("features must be an object")
			}
			if x, ok := fm["all_activities_open"].(bool); ok {
				cur.Features.AllActivitiesOpen = x
			}
			if x, ok := fm["skip_tutorial"].(bool); ok {
				cur.Features.SkipTutorial = x
			}
			continue
		}
		if !allowed[k] {
			continue
		}
		base[k] = v
	}
	// 用合并后的基础表重建（保留 Features 的字段覆盖）
	nb, _ := json.Marshal(base)
	var out Config
	if err := json.Unmarshal(nb, &out); err != nil {
		return cur, err
	}
	out.Features = cur.Features
	out.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if out.TTLSec <= 0 {
		out.TTLSec = 300
	}
	return out, nil
}

func (s *Service) persist(c Config) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, b, 0o644)
}

// POST /admin/bootstrap/reload —— 从文件重新加载（外部直接改文件后触发）。
func (s *Service) handleReload(w http.ResponseWriter, r *http.Request) {
	if !s.authOK(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if err := s.load(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "message": "bootstrap reloaded"})
}
