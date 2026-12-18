// Package portal 实现「运营平台」：双角色登录、玩家商城/签到/平台币/仓库/提取，
// 以及管理员的物品发放/公告/活动/卡池/商城管理/权限/审计。
//
// 数据全部落在 DATA_DIR 下的 portal.json，并发安全，重启不丢。
// 面向未来的 DB 迁移：所有状态集中在 PortalStore，替换持久化实现即可。
package portal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Role 角色
const (
	RoleSuperAdmin = "super_admin"
	RoleGMAdmin    = "gm_admin"
	RoleCS         = "cs"
	RolePlayer     = "player"
)

// Account 平台账号（玩家 + 管理员共用一张表，靠 role 区分）。
// 玩家账号与 auth 包共用 username/password 体系；管理员在 seeding 时创建。
type Account struct {
	UID          string `json:"uid"`
	Username     string `json:"username"`
	Nickname     string `json:"nickname"`
	Role         string `json:"role"`
	PasswordHash string `json:"passwordHash"`
	Salt         string `json:"salt"`
	Permissions  []string `json:"permissions,omitempty"`
	ServerID     string `json:"serverId,omitempty"` // 已绑定的游戏区服
	CreatedAt    string `json:"createdAt"`
	LastLoginAt  string `json:"lastLoginAt,omitempty"`
}

// Wallet 平台币钱包
type Wallet struct {
	UID          string `json:"uid"`
	Coins        int64  `json:"coins"`
	LastSignin   string `json:"lastSignin"`   // YYYY-MM-DD
	SigninStreak int    `json:"signinStreak"`
}

// ShopItem 商城商品
type ShopItem struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Category string        `json:"category"`
	Desc     string        `json:"desc"`
	Price    int64         `json:"price"`
	Icon     string        `json:"icon,omitempty"`
	Stock    int           `json:"stock"`    // -1 = 无限
	Enabled  bool          `json:"enabled"`
	Items    []GrantItem   `json:"items"`    // 购买后发放的物品列表
	CreatedAt string       `json:"createdAt"`
}

// GrantItem 一个物品条目
type GrantItem struct {
	ItemID string `json:"itemId"`
	Count  int    `json:"count"`
	Name   string `json:"name,omitempty"`
}

// WarehouseRow 仓库行
type WarehouseRow struct {
	ID        string `json:"id"`
	UID       string `json:"uid"`
	ItemID    string `json:"itemId"`
	Name      string `json:"name"`
	Count     int    `json:"count"`
	Source    string `json:"source"` // buy / gm
	CreatedAt string `json:"createdAt"`
}

// Delivery 待发放（→ 游戏邮件附件）
type Delivery struct {
	ID        string `json:"id"`
	UID       string `json:"uid"`
	ItemID    string `json:"itemId"`
	Name      string `json:"name"`
	Count     int    `json:"count"`
	Reason    string `json:"reason"`
	Status    string `json:"status"` // pending / sent
	CreatedAt string `json:"createdAt"`
}

// Notice 公告
type Notice struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Type      string `json:"type"`     // system / activity / general
	Content   string `json:"content"`
	Priority  int    `json:"priority"`
	Status    string `json:"status"`   // draft / published / offline
	CreatedAt string `json:"createdAt"`
}

// Activity 活动
type Activity struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	Enabled bool                   `json:"enabled"`
	StartAt string                 `json:"startAt,omitempty"`
	EndAt   string                 `json:"endAt,omitempty"`
	Config  map[string]interface{} `json:"config,omitempty"`
}

// GachaPool 卡池
type GachaPool struct {
	ID       string                 `json:"id"`
	Name     string                 `json:"name"`
	UPRoles  []string               `json:"upRoles"`
	BaseRate float64                `json:"baseRate"`
	Pity     int                    `json:"pity"`
	Enabled  bool                   `json:"enabled"`
	Config   map[string]interface{} `json:"config,omitempty"`
}

// AuditLog 操作日志
type AuditLog struct {
	ID        string `json:"id"`
	Operator  string `json:"operator"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"createdAt"`
}

// RedeemCode 兑换码：管理员创建，玩家输入兑换到仓库。
type RedeemCode struct {
	Code      string       `json:"code"`      // 兑换码（大写，唯一）
	Items     []GrantItem  `json:"items"`     // 可兑换的奖励列表
	MaxUses   int          `json:"maxUses"`   // 最大兑换次数；0=不限
	UsedCount int          `json:"usedCount"` // 已兑换次数
	ExpiresAt string       `json:"expiresAt"` // RFC3339；空=永不过期
	Enabled   bool         `json:"enabled"`
	Note      string       `json:"note"`
	CreatedAt string       `json:"createdAt"`
}

// RedeemLog 兑换记录（谁、何时、用了什么码）。
type RedeemLog struct {
	ID        string `json:"id"`
	UID       string `json:"uid"`
	Username  string `json:"username"`
	Code      string `json:"code"`
	CreatedAt string `json:"createdAt"`
}

// Data 平台全量数据
type Data struct {
	Accounts   []*Account      `json:"accounts"`
	Wallets    map[string]*Wallet `json:"wallets"`
	ShopItems  []*ShopItem     `json:"shopItems"`
	Warehouse  []*WarehouseRow `json:"warehouse"`
	Deliveries []*Delivery     `json:"deliveries"`
	Notices    []*Notice       `json:"notices"`
	Activities []*Activity     `json:"activities"`
	GachaPools []*GachaPool    `json:"gachaPools"`
	AuditLogs  []*AuditLog     `json:"auditLogs"`
	RedeemCodes []*RedeemCode  `json:"redeemCodes"`
	RedeemLogs  []*RedeemLog   `json:"redeemLogs"`
}

// PortalStore 并发安全的数据存储。
type PortalStore struct {
	mu   sync.RWMutex
	path string
	data Data
}

func NewPortalStore(dir string) *PortalStore {
	_ = os.MkdirAll(dir, 0o755)
	p := &PortalStore{path: filepath.Join(dir, "portal.json")}
	p.load()
	if p.data.Wallets == nil {
		p.data.Wallets = map[string]*Wallet{}
	}
	return p
}

func (s *PortalStore) load() {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var d Data
	if json.Unmarshal(b, &d) == nil {
		s.data = d
	}
	if s.data.Wallets == nil {
		s.data.Wallets = map[string]*Wallet{}
	}
}

// EnsureDefaults 由外部在构造后调用一次，灌入种子数据（定义在 defaults.go）。
func (s *PortalStore) EnsureDefaults() { s.ensureDefaults() }

// persist 必须在持锁状态下调用。
func (s *PortalStore) persist() {
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	_ = os.WriteFile(tmp, b, 0o600)
	_ = os.Rename(tmp, s.path)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func newID(prefix string) string {
	return prefix + time.Now().UTC().Format("20060102150405.000000000")
}
