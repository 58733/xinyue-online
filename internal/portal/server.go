package portal

// server.go —— 区服选择与人数上限（默认 3 服 × 500 人）。
// 区服定义由 bootstrap 配置注入（可后台热改），本包只负责：
//   1) 统计每个区的已绑定人数；2) 进入时校验上限并绑定账号；3) 允许换服。

import (
	"net/http"
	"sort"
)

// ServerDef 与 bootstrap.ServerDef 同构（避免包耦合，用最小字段）。
type ServerDef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Capacity int    `json:"capacity"`
	Status   string `json:"status"`
}

// serverProvider 返回当前区服定义；由 main 注入（读 bootstrap 配置）。
type serverProvider func() []ServerDef

func (s *Service) SetServerProvider(p serverProvider) { s.serverDefs = p }

// ---- 玩家端：区服列表 / 进入 ----

func (s *Service) handleServers(w http.ResponseWriter, r *http.Request) {
	defs := []ServerDef{}
	if s.serverDefs != nil {
		defs = s.serverDefs()
	}
	a := accountOf(r)
	s.store.mu.RLock()
	counts := map[string]int{}
	for _, acc := range s.store.data.Accounts {
		if acc.ServerID != "" && acc.Role == RolePlayer {
			counts[acc.ServerID]++
		}
	}
	curServer := a.ServerID
	s.store.mu.RUnlock()

	out := make([]map[string]interface{}, 0, len(defs))
	for _, d := range defs {
		n := counts[d.ID]
		status := d.Status
		if status == "" { status = "open" }
		if n >= d.Capacity && status == "open" { status = "full" }
		out = append(out, map[string]interface{}{
			"id": d.ID, "name": d.Name, "capacity": d.Capacity,
			"players": n, "status": status, "selected": d.ID == curServer,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) < out[j]["id"].(string) })
	writeJSON(w, 200, map[string]interface{}{
		"servers": out, "currentServer": curServer,
	})
}

func (s *Service) handleServerEnter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"}); return
	}
	a := accountOf(r)
	var req struct{ ServerID string `json:"serverId"` }
	_ = readJSON(r, &req)
	if req.ServerID == "" {
		writeJSON(w, 400, map[string]string{"error": "请选择区服"}); return
	}

	// 找区服定义
	var def *ServerDef
	if s.serverDefs != nil {
		for _, d := range s.serverDefs() {
			if d.ID == req.ServerID { dd := d; def = &dd; break }
		}
	}
	if def == nil {
		writeJSON(w, 404, map[string]string{"error": "区服不存在"}); return
	}
	if def.Status == "maintenance" {
		writeJSON(w, 400, map[string]string{"error": "该区服维护中"}); return
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	// 若已在本服，直接成功
	if a.ServerID == req.ServerID {
		writeJSON(w, 200, map[string]interface{}{"ok": true, "serverId": req.ServerID, "name": def.Name}); return
	}
	// 统计目标服人数
	n := 0
	for _, acc := range s.store.data.Accounts {
		if acc.ServerID == req.ServerID && acc.Role == RolePlayer { n++ }
	}
	if def.Capacity > 0 && n >= def.Capacity {
		writeJSON(w, 400, map[string]string{"error": "该区服已满，请选择其他区服"}); return
	}
	// 绑定（从 store 里找同一指针改，确保持久化）
	for _, acc := range s.store.data.Accounts {
		if acc.UID == a.UID { acc.ServerID = req.ServerID; break }
	}
	s.store.persist()
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "serverId": req.ServerID, "name": def.Name,
		"message": "已进入 " + def.Name,
	})
}
