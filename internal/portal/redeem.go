package portal

// redeem.go —— 兑换码系统。
// 管理员在后台创建兑换码（绑定奖励/次数/有效期），玩家输入兑换码把奖励领进仓库，
// 之后走既有「一键提取」链路进游戏邮箱。并发安全，兑换与次数递增在同一把锁内完成。

import (
	"net/http"
	"strings"
	"time"
)

func normalizeCode(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

// ---- 管理端：兑换码列表 / 创建更新 / 删除 ----

func (s *Service) handleAdminRedeem(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	switch r.Method {
	case http.MethodGet:
		s.store.mu.RLock()
		items := make([]RedeemCode, len(s.store.data.RedeemCodes))
		for i, c := range s.store.data.RedeemCodes {
			items[i] = *c
		}
		logs := make([]RedeemLog, len(s.store.data.RedeemLogs))
		for i, l := range s.store.data.RedeemLogs {
			logs[i] = *l
		}
		s.store.mu.RUnlock()
		writeJSON(w, 200, map[string]interface{}{"codes": items, "logs": logs})
	case http.MethodPost:
		var c RedeemCode
		_ = readJSON(r, &c)
		c.Code = normalizeCode(c.Code)
		if c.Code == "" {
			writeJSON(w, 400, map[string]string{"error": "兑换码不能为空"}); return
		}
		if len(c.Items) == 0 {
			writeJSON(w, 400, map[string]string{"error": "至少一个奖励"}); return
		}
		if c.CreatedAt == "" { c.CreatedAt = now() }
		s.store.mu.Lock()
		replaced := false
		for i, old := range s.store.data.RedeemCodes {
			if old.Code == c.Code {
				c.UsedCount = old.UsedCount // 保留已用次数
				s.store.data.RedeemCodes[i] = &c
				replaced = true
				break
			}
		}
		if !replaced { s.store.data.RedeemCodes = append(s.store.data.RedeemCodes, &c) }
		s.store.persist()
		s.store.mu.Unlock()
		s.audit(a.Username, "redeem_save", c.Code, strings.Join(itemNames(c.Items), ","))
		writeJSON(w, 200, map[string]string{"status": "ok"})
	case http.MethodDelete:
		code := normalizeCode(r.URL.Query().Get("code"))
		s.store.mu.Lock()
		kept := make([]*RedeemCode, 0, len(s.store.data.RedeemCodes))
		for _, c := range s.store.data.RedeemCodes {
			if c.Code != code { kept = append(kept, c) }
		}
		s.store.data.RedeemCodes = kept
		s.store.persist()
		s.store.mu.Unlock()
		s.audit(a.Username, "redeem_delete", code, "")
		writeJSON(w, 200, map[string]string{"status": "ok"})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

func itemNames(items []GrantItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		n := it.Name
		if n == "" { n = it.ItemID }
		out = append(out, n+"x"+itoa(it.Count))
	}
	return out
}

// ---- 玩家端：兑换 ----

func (s *Service) handleRedeem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"}); return
	}
	a := accountOf(r)
	var req struct{ Code string `json:"code"` }
	_ = readJSON(r, &req)
	code := normalizeCode(req.Code)
	if code == "" {
		writeJSON(w, 400, map[string]string{"error": "请输入兑换码"}); return
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()

	var codeRow *RedeemCode
	for _, c := range s.store.data.RedeemCodes {
		if c.Code == code { codeRow = c; break }
	}
	if codeRow == nil {
		writeJSON(w, 404, map[string]string{"error": "兑换码不存在"}); return
	}
	if !codeRow.Enabled {
		writeJSON(w, 400, map[string]string{"error": "兑换码已停用"}); return
	}
	if codeRow.ExpiresAt != "" {
		exp, err := time.Parse(time.RFC3339, codeRow.ExpiresAt)
		if err == nil && time.Now().After(exp) {
			writeJSON(w, 400, map[string]string{"error": "兑换码已过期"}); return
		}
	}
	if codeRow.MaxUses > 0 && codeRow.UsedCount >= codeRow.MaxUses {
		writeJSON(w, 400, map[string]string{"error": "兑换码已被领完"}); return
	}
	// 同一账号重复兑换检查
	for _, l := range s.store.data.RedeemLogs {
		if l.UID == a.UID && l.Code == code {
			writeJSON(w, 400, map[string]string{"error": "你已兑换过该码"}); return
		}
	}

	// 发奖入仓库 + 次数递增 + 记录（同一锁内）
	for _, it := range codeRow.Items {
		s.store.data.Warehouse = append(s.store.data.Warehouse, &WarehouseRow{
			ID: newID("wh_"), UID: a.UID, ItemID: it.ItemID, Name: it.Name,
			Count: it.Count, Source: "redeem:" + code, CreatedAt: now(),
		})
	}
	codeRow.UsedCount++
	s.store.data.RedeemLogs = append(s.store.data.RedeemLogs, &RedeemLog{
		ID: newID("rd_"), UID: a.UID, Username: a.Username, Code: code, CreatedAt: now(),
	})
	s.store.persist()
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "message": "兑换成功，奖励已放入仓库", "items": itemNames(codeRow.Items),
	})
}
