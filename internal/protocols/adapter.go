package protocols

import (
	"context"
	"time"
)

type EngineType string

const (
	EngineXray     EngineType = "xray"
	EngineSingBox  EngineType = "singbox"
	EngineWG       EngineType = "wireguard"
	EngineOpenVPN  EngineType = "openvpn"
	EngineIPsec    EngineType = "ipsec"
)

// ClientProfile مشخصات یک کاربر برای همگام‌سازی با موتورهای پروتکل روی نود
type ClientProfile struct {
	Username       string    `json:"username"`
	UUID           string    `json:"uuid"`
	Password       string    `json:"password"`
	WGPrivateKey   string    `json:"wg_private_key,omitempty"`
	WGPublicKey    string    `json:"wg_public_key,omitempty"`
	WGAssignedIP   string    `json:"wg_assigned_ip,omitempty"` // مثال: 10.66.0.12/32
	SpeedLimitKbps int64     `json:"speed_limit_kbps"`
	MaxDevices     int       `json:"max_devices"`
	ExpiresAt      time.Time `json:"expires_at"`
	Active         bool      `json:"active"`
}

// EngineAdapter قراردادی است که هر موتور پروتکل روی نود باید پیاده‌سازی کند
type EngineAdapter interface {
	Engine() EngineType
	SystemdUnit() string
	ValidateClients(clients []ClientProfile) error
	RenderConfig(clients []ClientProfile) ([]byte, error)
	ApplyConfig(ctx context.Context, clients []ClientProfile) error
}