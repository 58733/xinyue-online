package portal

import (
	"net/http"
	"sort"
	"strings"
)

// ---- 概览 ----

func (s *Service) handleSummary(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	coins := int64(0)
	for _, wal := range s.store.data.Wallets { coins += wal.Coins }
	pending := 0
	for _, d := range s.store.data.Deliveries { if d.Status == "pending" { pending++ } }
	writeJSON(w, 200, map[string]interface{}{
		"players": len(s.store.data.Accounts), "orders": len(s.store.data.Warehouse),
		"totalCoins": coins, "pendingDeliveries": pending,
		"notices": len(s.store.data.Notices), "activities": len(s.store.data.Activities),
		"gachaPools": len(s.store.data.GachaPools), "logs": len(s.store.data.AuditLogs),
	})
}

// ---- 发放物品 ----

func (s *Service) handleGrant(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"}); return
	}
	a := accountOf(r)
	var req struct {
		Target string `json:"target"` // uid 或 username
		ItemID string `json:"itemId"`
		Name   string `json:"name"`
		Count  int    `json:"count"`
		Reason string `json:"reason"`
	}
	_ = readJSON(r, &req)
	if req.Count <= 0 { req.Count = 1 }

	s.store.mu.Lock()
	var target *Account
	for _, ac := range s.store.data.Accounts {
		if ac.UID == req.Target || ac.Username == req.Target { target = ac; break }
	}
	if target == nil {
		s.store.mu.Unlock()
		writeJSON(w, 404, map[string]string{"error": "玩家不存在"}); return
	}
	s.store.data.Deliveries = append(s.store.data.Deliveries, &Delivery{
		ID: newID("dv_"), UID: target.UID, ItemID: req.ItemID, Name: req.Name,
		Count: req.Count, Reason: req.Reason, Status: "pending", CreatedAt: now(),
	})
	s.store.persist()
	s.store.mu.Unlock()
	s.audit(a.Username, "grant_item", target.Username, req.ItemID+" x"+itoa(req.Count))
	writeJSON(w, 200, map[string]string{"status": "ok", "message": "发放成功，已入待发放队列"})
}

// ---- 公告管理 ----

func (s *Service) handleAdminNotices(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	switch r.Method {
	case http.MethodGet:
		s.store.mu.RLock()
		items := make([]Notice, len(s.store.data.Notices))
		for i, n := range s.store.data.Notices { items[i] = *n }
		s.store.mu.RUnlock()
		sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt > items[j].CreatedAt })
		writeJSON(w, 200, map[string]interface{}{"notices": items})
	case http.MethodPost:
		var n Notice
		_ = readJSON(r, &n)
		s.store.mu.Lock()
		if n.ID == "" { n.ID = newID("nt_") }
		if n.CreatedAt == "" { n.CreatedAt = now() }
		replaced := false
		for i, old := range s.store.data.Notices {
			if old.ID == n.ID { s.store.data.Notices[i] = &n; replaced = true; break }
		}
		if !replaced { s.store.data.Notices = append(s.store.data.Notices, &n) }
		s.store.persist()
		s.store.mu.Unlock()
		s.audit(a.Username, "notice_save", n.ID, n.Title)
		writeJSON(w, 200, map[string]string{"status": "ok"})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

// ---- 活动管理 ----

func (s *Service) handleActivities(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	switch r.Method {
	case http.MethodGet:
		s.store.mu.RLock()
		items := make([]Activity, len(s.store.data.Activities))
		for i, x := range s.store.data.Activities { items[i] = *x }
		s.store.mu.RUnlock()
		writeJSON(w, 200, map[string]interface{}{"activities": items})
	case http.MethodPost:
		var x Activity
		_ = readJSON(r, &x)
		s.store.mu.Lock()
		if x.ID == "" { x.ID = newID("act_") }
		replaced := false
		for i, old := range s.store.data.Activities {
			if old.ID == x.ID { s.store.data.Activities[i] = &x; replaced = true; break }
		}
		if !replaced { s.store.data.Activities = append(s.store.data.Activities, &x) }
		s.store.persist()
		s.store.mu.Unlock()
		s.audit(a.Username, "activity_save", x.ID, x.Name+" enabled="+boolStr(x.Enabled))
		writeJSON(w, 200, map[string]string{"status": "ok"})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

// ---- 卡池/角色/概率 ----

func (s *Service) handleGacha(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	switch r.Method {
	case http.MethodGet:
		s.store.mu.RLock()
		items := make([]GachaPool, len(s.store.data.GachaPools))
		for i, x := range s.store.data.GachaPools { items[i] = *x }
		s.store.mu.RUnlock()
		writeJSON(w, 200, map[string]interface{}{"gachaPools": items})
	case http.MethodPost:
		var x GachaPool
		_ = readJSON(r, &x)
		s.store.mu.Lock()
		if x.ID == "" { x.ID = newID("gacha_") }
		replaced := false
		for i, old := range s.store.data.GachaPools {
			if old.ID == x.ID { s.store.data.GachaPools[i] = &x; replaced = true; break }
		}
		if !replaced { s.store.data.GachaPools = append(s.store.data.GachaPools, &x) }
		s.store.persist()
		s.store.mu.Unlock()
		s.audit(a.Username, "gacha_save", x.ID, x.Name)
		writeJSON(w, 200, map[string]string{"status": "ok"})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

// ---- 商城管理 ----

func (s *Service) handleAdminShop(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	switch r.Method {
	case http.MethodGet:
		s.store.mu.RLock()
		items := make([]ShopItem, len(s.store.data.ShopItems))
		for i, x := range s.store.data.ShopItems { items[i] = *x }
		s.store.mu.RUnlock()
		writeJSON(w, 200, map[string]interface{}{"items": items})
	case http.MethodPost:
		var x ShopItem
		_ = readJSON(r, &x)
		s.store.mu.Lock()
		if x.ID == "" { x.ID = newID("sku_") }
		if x.CreatedAt == "" { x.CreatedAt = now() }
		replaced := false
		for i, old := range s.store.data.ShopItems {
			if old.ID == x.ID { s.store.data.ShopItems[i] = &x; replaced = true; break }
		}
		if !replaced { s.store.data.ShopItems = append(s.store.data.ShopItems, &x) }
		s.store.persist()
		s.store.mu.Unlock()
		s.audit(a.Username, "shop_save", x.ID, x.Name)
		writeJSON(w, 200, map[string]string{"status": "ok"})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

// ---- 玩家账号列表 ----

func (s *Service) handleAccounts(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	out := make([]map[string]interface{}, 0)
	for _, a := range s.store.data.Accounts {
		coins := int64(0)
		if wal := s.store.data.Wallets[a.UID]; wal != nil { coins = wal.Coins }
		out = append(out, map[string]interface{}{
			"uid": a.UID, "username": a.Username, "nickname": a.Nickname,
			"role": a.Role, "coins": coins, "lastLoginAt": a.LastLoginAt, "createdAt": a.CreatedAt,
		})
	}
	s.store.mu.RUnlock()
	writeJSON(w, 200, map[string]interface{}{"accounts": out, "count": len(out)})
}

// ---- 操作日志 ----

func (s *Service) handleLogs(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	logs := make([]AuditLog, len(s.store.data.AuditLogs))
	for i, l := range s.store.data.AuditLogs { logs[i] = *l }
	s.store.mu.RUnlock()
	sort.Slice(logs, func(i, j int) bool { return logs[i].CreatedAt > logs[j].CreatedAt })
	writeJSON(w, 200, map[string]interface{}{"logs": logs})
}

// ---- 管理员与权限 ----

func (s *Service) handleAdmins(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	switch r.Method {
	case http.MethodGet:
		s.store.mu.RLock()
		out := make([]map[string]interface{}, 0)
		for _, ac := range s.store.data.Accounts {
			if ac.Role != RolePlayer {
				out = append(out, ac.public())
			}
		}
		s.store.mu.RUnlock()
		writeJSON(w, 200, map[string]interface{}{"admins": out})
	case http.MethodPost:
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Role     string `json:"role"`
		}
		_ = readJSON(r, &req)
		if req.Role == "" { req.Role = RoleGMAdmin }
		if req.Role == RoleSuperAdmin {
			writeJSON(w, 400, map[string]string{"error": "不能创建超级管理员"}); return
		}
		s.store.mu.Lock()
		for _, ac := range s.store.data.Accounts {
			if strings.EqualFold(ac.Username, req.Username) {
				s.store.mu.Unlock()
				writeJSON(w, 409, map[string]string{"error": "账号已存在"}); return
			}
		}
		if len(req.Password) < 6 { req.Password = "123456" }
		s.store.data.Accounts = append(s.store.data.Accounts, newAdmin(req.Username, req.Password, req.Role, now()))
		s.store.persist()
		s.store.mu.Unlock()
		s.audit(a.Username, "admin_create", req.Username, req.Role)
		writeJSON(w, 200, map[string]string{"status": "ok"})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

// ---- 小工具 ----

func itoa(n int) string {
	if n == 0 { return "0" }
	neg := n < 0
	if neg { n = -n }
	buf := make([]byte, 0, 12)
	for n > 0 { buf = append(buf, byte('0'+n%10)); n /= 10 }
	if neg { buf = append(buf, '-') }
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 { buf[i], buf[j] = buf[j], buf[i] }
	return string(buf)
}

func boolStr(b bool) string { if b { return "true" }; return "false" }

