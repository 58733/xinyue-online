// Package admin 提供管理后台 HTTP API —— 即「管理网站」的插口。
//
// 所有接口挂在游戏服的 /admin 路径下，Railway 免费版单端口即可访问。
// 当前只读展示 + 热重载，账号写入/多玩家隔离的 API 位置已在 TODO 中标出，
// 后续管理网站前端可直接消费这些 JSON 接口。
package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"xinyue-online/internal/game"
	"xinyue-online/internal/state"
)

// Register 把管理 API 注册到 mux 的 /admin 前缀下。
func Register(mux *http.ServeMux, store state.Store, g *game.Server) {
	c := &ctx{store: store, game: g}
	mux.HandleFunc("/admin", c.wrap(c.index))
	mux.HandleFunc("/admin/", c.wrap(c.index))
	mux.HandleFunc("/admin/health", c.wrap(c.health))
	mux.HandleFunc("/admin/stats", c.wrap(c.stats))
	mux.HandleFunc("/admin/accounts", c.wrap(c.accounts))
	mux.HandleFunc("/admin/templates", c.wrap(c.templates))
	mux.HandleFunc("/admin/configs", c.wrap(c.configs))
	mux.HandleFunc("/admin/config", c.wrap(c.config))
	mux.HandleFunc("/admin/reply", c.wrap(c.reply))
	mux.HandleFunc("/admin/logs", c.wrap(c.logs))
	mux.HandleFunc("/admin/reload", c.wrap(c.reload))
}

type ctx struct {
	store state.Store
	game  *game.Server
}

type handler func(w http.ResponseWriter, r *http.Request)

func (c *ctx) wrap(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		// TODO(admin): 在此加 token/会话鉴权，保护管理接口（联网后必须）。
		h(w, r)
	}
}

func (c *ctx) index(w http.ResponseWriter, r *http.Request) {
	fmt.Fprint(w, `{"service":"xinyue-online-admin","endpoints":["/admin/health","/admin/stats","/admin/accounts","/admin/templates","/admin/configs","/admin/config?name=","/admin/reply?func=","/admin/logs","/admin/reload","/admin/bootstrap","/admin/bootstrap/reload"],"/bootstrap":"客户端启动拉取的运行时配置（免重装热接入）","note":"管理网站插口已就绪；/admin/bootstrap 可热改服务端地址/全活动/跳过教程等开关"}`)
}

func (c *ctx) health(w http.ResponseWriter, r *http.Request) {
	fmt.Fprint(w, `{"status":"ok"}`)
}

func (c *ctx) stats(w http.ResponseWriter, r *http.Request) {
	st := c.store.Stats()
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"store":         st,
		"templateCount": len(c.game.TemplateNames()),
		"configCount":   len(c.game.ConfigNames()),
	})
}

func (c *ctx) accounts(w http.ResponseWriter, r *http.Request) {
	list := c.store.ListAccounts()
	// TODO(admin): POST 创建账号 / DELETE 封禁 / 编辑存档（多账号联网网站的写接口）
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"accounts": list, "count": len(list)})
}

func (c *ctx) templates(w http.ResponseWriter, r *http.Request) {
	names := c.game.TemplateNames()
	sort.Strings(names)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"templates": names, "count": len(names)})
}

func (c *ctx) configs(w http.ResponseWriter, r *http.Request) {
	names := c.game.ConfigNames()
	sort.Strings(names)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"configs": names, "count": len(names)})
}

func (c *ctx) config(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	raw, ok := c.game.ConfigRaw(name)
	if !ok {
		http.Error(w, `{"error":"config not found"}`, http.StatusNotFound)
		return
	}
	w.Write(raw)
}

func (c *ctx) reply(w http.ResponseWriter, r *http.Request) {
	fn := r.URL.Query().Get("func")
	h, ok := c.game.DumpTemplateHex(fn)
	if !ok {
		http.Error(w, `{"error":"template not found"}`, http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"funcName": fn, "replyHex": h})
}

func (c *ctx) logs(w http.ResponseWriter, r *http.Request) {
	n := 50
	if v := r.URL.Query().Get("n"); v != "" {
		fmt.Sscanf(v, "%d", &n)
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"logs": c.game.RecentLogs(n)})
}

func (c *ctx) reload(w http.ResponseWriter, r *http.Request) {
	c.game.ReloadConfig()
	fmt.Fprint(w, `{"status":"ok","message":"config reloaded"}`)
}
