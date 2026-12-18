package portal

import (
	"net/http"
	"sort"
	"time"
)

const signinReward int64 = 10

func todayStr() string { return time.Now().Format("2006-01-02") }

// ---- 钱包 / 签到 ----

func (s *Service) handleWallet(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	s.store.mu.RLock()
	wal := s.store.data.Wallets[a.UID]
	s.store.mu.RUnlock()
	if wal == nil {
		writeJSON(w, 200, map[string]interface{}{"uid": a.UID, "coins": 0, "signedToday": false, "streak": 0})
		return
	}
	writeJSON(w, 200, map[string]interface{}{
		"uid": a.UID, "coins": wal.Coins,
		"signedToday": wal.LastSignin == todayStr(), "streak": wal.SigninStreak,
	})
}

func (s *Service) handleSignin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"}); return
	}
	a := accountOf(r)
	today := todayStr()
	s.store.mu.Lock()
	wal := s.store.data.Wallets[a.UID]
	if wal == nil {
		wal = &Wallet{UID: a.UID}
		s.store.data.Wallets[a.UID] = wal
	}
	if wal.LastSignin == today {
		s.store.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": false, "message": "今日已签到", "coins": wal.Coins})
		return
	}
	// 连续天数
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	if wal.LastSignin == yesterday {
		wal.SigninStreak++
	} else {
		wal.SigninStreak = 1
	}
	wal.Coins += signinReward
	wal.LastSignin = today
	coins := wal.Coins
	streak := wal.SigninStreak
	s.store.persist()
	s.store.mu.Unlock()
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "message": "签到成功", "reward": signinReward,
		"coins": coins, "streak": streak,
	})
}

// ---- 商城 ----

func (s *Service) handleShopList(w http.ResponseWriter, r *http.Request) {
	cat := r.URL.Query().Get("category")
	s.store.mu.RLock()
	items := make([]ShopItem, 0)
	for _, it := range s.store.data.ShopItems {
		if !it.Enabled { continue }
		if cat != "" && it.Category != cat { continue }
		items = append(items, *it)
	}
	s.store.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	// 分类列表
	cats := map[string]bool{}
	for _, it := range items { cats[it.Category] = true }
	catList := make([]string, 0, len(cats))
	for c := range cats { catList = append(catList, c) }
	sort.Strings(catList)
	writeJSON(w, 200, map[string]interface{}{"items": items, "categories": catList})
}

func (s *Service) handleBuy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"}); return
	}
	a := accountOf(r)
	var req struct{ ItemID string `json:"itemId"` }
	_ = readJSON(r, &req)

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	var item *ShopItem
	for _, it := range s.store.data.ShopItems {
		if it.ID == req.ItemID { item = it; break }
	}
	if item == nil || !item.Enabled {
		writeJSON(w, 404, map[string]string{"error": "商品不存在或已下架"}); return
	}
	if item.Stock == 0 {
		writeJSON(w, 400, map[string]string{"error": "库存不足"}); return
	}
	wal := s.store.data.Wallets[a.UID]
	if wal == nil {
		wal = &Wallet{UID: a.UID}
		s.store.data.Wallets[a.UID] = wal
	}
	if wal.Coins < item.Price {
		writeJSON(w, 400, map[string]interface{}{"error": "平台币不足", "need": item.Price, "have": wal.Coins}); return
	}
	// 扣币 + 入仓库 + 库存（同一锁内完成，防超卖）
	wal.Coins -= item.Price
	if item.Stock > 0 { item.Stock-- }
	for _, gi := range item.Items {
		s.store.data.Warehouse = append(s.store.data.Warehouse, &WarehouseRow{
			ID: newID("wh_"), UID: a.UID, ItemID: gi.ItemID, Name: gi.Name,
			Count: gi.Count, Source: "buy", CreatedAt: now(),
		})
	}
	s.store.persist()
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "message": "购买成功，已放入仓库", "coins": wal.Coins,
	})
}

// ---- 仓库 / 提取 ----

func (s *Service) handleWarehouse(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	s.store.mu.RLock()
	rows := make([]WarehouseRow, 0)
	for _, row := range s.store.data.Warehouse {
		if row.UID == a.UID { rows = append(rows, *row) }
	}
	s.store.mu.RUnlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt > rows[j].CreatedAt })
	writeJSON(w, 200, map[string]interface{}{"rows": rows, "count": len(rows)})
}

// 一键提取：把该玩家仓库全部行转成待发放游戏邮件，清空仓库。
func (s *Service) handleWithdraw(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"}); return
	}
	a := accountOf(r)
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	kept := make([]*WarehouseRow, 0)
	moved := 0
	for _, row := range s.store.data.Warehouse {
		if row.UID == a.UID {
			s.store.data.Deliveries = append(s.store.data.Deliveries, &Delivery{
				ID: newID("dv_"), UID: a.UID, ItemID: row.ItemID, Name: row.Name,
				Count: row.Count, Reason: "商城提取", Status: "pending", CreatedAt: now(),
			})
			moved++
		} else {
			kept = append(kept, row)
		}
	}
	s.store.data.Warehouse = kept
	if moved > 0 { s.store.persist() }
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "message": "已提取到游戏邮箱", "moved": moved,
	})
}

// ---- 公告 ----

func (s *Service) handleNotices(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	items := make([]Notice, 0)
	for _, n := range s.store.data.Notices {
		if n.Status == "published" { items = append(items, *n) }
	}
	s.store.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].Priority > items[j].Priority })
	writeJSON(w, 200, map[string]interface{}{"notices": items})
}
