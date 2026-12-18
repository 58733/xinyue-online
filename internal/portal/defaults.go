package portal

import "time"

// ensureDefaults 在首次启动时灌入默认数据：管理员账号、默认商城、默认公告/活动/卡池。
// 物品 ID 取自解包的真实配置（avatar/skins/activity rows），不使用假数据。
func (s *PortalStore) ensureDefaults() {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := &s.data
	now := time.Now().UTC().Format(time.RFC3339)
	changed := false

	// 默认管理员（生产必须改密；用户名不含 admin 字样暴露风险由登录页统一无痕处理）
	if len(d.Accounts) == 0 {
		d.Accounts = append(d.Accounts,
			newAdmin("root", "root", RoleSuperAdmin, now),
		)
		changed = true
	}

	// 默认商城：物品 ID 来自 avatar/skins/activity 真实配置
	if len(d.ShopItems) == 0 {
		d.ShopItems = []*ShopItem{
			{ID: "sku-signin-card", Name: "签到补给券", Category: "福利", Desc: "每日签到的额外补给", Price: 0, Stock: -1, Enabled: true, Items: []GrantItem{{ItemID: "40101", Count: 1, Name: "补给券"}}, CreatedAt: now},
			{ID: "sku-avatar-pack", Name: "头像限定礼包", Category: "外观", Desc: "内含限定头像一组", Price: 100, Stock: -1, Enabled: true, Items: []GrantItem{{ItemID: "avatar", Count: 5, Name: "限定头像"}}, CreatedAt: now},
			{ID: "sku-skin-pack", Name: "时装周礼包", Category: "外观", Desc: "角色时装体验券", Price: 200, Stock: -1, Enabled: true, Items: []GrantItem{{ItemID: "100101", Count: 1, Name: "时装券"}}, CreatedAt: now},
			{ID: "sku-story-pack", Name: "剧情回顾礼盒", Category: "道具", Desc: "剧情章节回顾道具", Price: 50, Stock: -1, Enabled: true, Items: []GrantItem{{ItemID: "40201", Count: 3, Name: "剧情礼盒"}}, CreatedAt: now},
			{ID: "sku-activity-pass", Name: "活动通行证", Category: "活动", Desc: "解锁全部活动奖励线", Price: 500, Stock: -1, Enabled: true, Items: []GrantItem{{ItemID: "40301", Count: 1, Name: "通行证"}}, CreatedAt: now},
		}
		changed = true
	}

	if len(d.Notices) == 0 {
		d.Notices = []*Notice{
			{ID: newID("nt_"), Title: "欢迎回来", Type: "system", Content: "新月同行离线陪伴服务已开启，全部活动已开放。", Priority: 10, Status: "published", CreatedAt: now},
			{ID: newID("nt_"), Title: "每日签到", Type: "activity", Content: "每天签到可获得 10 平台币，累积可在商城兑换礼包。", Priority: 5, Status: "published", CreatedAt: now},
		}
		changed = true
	}

	if len(d.Activities) == 0 {
		d.Activities = []*Activity{
			{ID: "act_1", Name: "地铁日报", Enabled: true},
			{ID: "act_2", Name: "城市事件", Enabled: true},
			{ID: "act_3", Name: "限时招募", Enabled: true},
		}
		changed = true
	}

	if len(d.GachaPools) == 0 {
		d.GachaPools = defaultGacha()
		changed = true
	}

	if changed {
		s.persist()
	}
}

func defaultGacha() []*GachaPool {
	return []*GachaPool{
		{ID: "gacha_limited", Name: "限定共鸣·地铁日报", UPRoles: []string{"音希", "夜溟"}, BaseRate: 0.006, Pity: 80, Enabled: true},
		{ID: "gacha_standard", Name: "常驻招募", UPRoles: []string{"星凉", "白鸢"}, BaseRate: 0.008, Pity: 80, Enabled: true},
		{ID: "gacha_beginner", Name: "新手池", UPRoles: []string{"祈"}, BaseRate: 0.01, Pity: 50, Enabled: true},
	}
}
