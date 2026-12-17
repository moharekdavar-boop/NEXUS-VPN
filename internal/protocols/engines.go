package protocols

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

type EngineType string

const (
	EngineXray        EngineType = "xray"
	EngineSingBox     EngineType = "singbox"
	EngineWG          EngineType = "wireguard"
	EngineAmneziaWG   EngineType = "amneziawg"
	EngineOpenVPN     EngineType = "openvpn"
	EngineIPsec       EngineType = "ipsec"
	EngineOpenConnect EngineType = "openconnect"
)

type ClientProfile struct {
	Username       string    `json:"username"`
	UUID           string    `json:"uuid"`
	Password       string    `json:"password"`
	WGPrivateKey   string    `json:"wg_private_key,omitempty"`
	WGPublicKey    string    `json:"wg_public_key,omitempty"`
	WGAssignedIP   string    `json:"wg_assigned_ip,omitempty"`
	SpeedLimitKbps int64     `json:"speed_limit_kbps"`
	MaxDevices     int       `json:"max_devices"`
	MaxIPs         int       `json:"max_ips"`
	ExpiresAt      time.Time `json:"expires_at"`
	Active         bool      `json:"active"`
}

type EngineAdapter interface {
	Engine() EngineType
	SystemdUnit() string
	ValidateClients(clients []ClientProfile) error
	RenderConfig(clients []ClientProfile) ([]byte, error)
	ApplyConfig(ctx context.Context, clients []ClientProfile) error
}

type NodeMetrics struct {
	Hostname   string    `json:"hostname"`
	GOOS       string    `json:"goos"`
	NumCPU     int       `json:"num_cpu"`
	Load1Min   string    `json:"load_1m"`
	MemTotalMB uint64    `json:"mem_total_mb"`
	MemFreeMB  uint64    `json:"mem_free_mb"`
	Timestamp  time.Time `json:"timestamp"`
}

func CollectNodeMetrics() NodeMetrics {
	host, _ := os.Hostname()
	m := NodeMetrics{
		Hostname:  host,
		GOOS:      runtime.GOOS,
		NumCPU:    runtime.NumCPU(),
		Timestamp: time.Now().UTC(),
	}
	if data, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) > 0 {
			m.Load1Min = fields[0]
		}
	}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		var totalKB, availKB uint64
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "MemTotal:") {
				_, _ = fmt.Sscanf(line, "MemTotal: %d kB", &totalKB)
			} else if strings.HasPrefix(line, "MemAvailable:") {
				_, _ = fmt.Sscanf(line, "MemAvailable: %d kB", &availKB)
			}
		}
		m.MemTotalMB = totalKB / 1024
		m.MemFreeMB = availKB / 1024
	}
	return m
}

func ValidateTransportSecurity(engine EngineType, protocol, transport, security string) error {
	proto := strings.ToLower(strings.TrimSpace(protocol))
	trans := strings.ToLower(strings.TrimSpace(transport))
	sec := strings.ToLower(strings.TrimSpace(security))

	if trans == "" {
		trans = "tcp"
	}
	if sec == "" {
		sec = "none"
	}

	switch engine {
	case EngineXray:
		validProto := map[string]bool{
			"vless": true, "vmess": true, "trojan": true, "shadowsocks": true,
			"dokodemo-door": true, "socks": true, "http": true,
		}
		if !validProto[proto] {
			return fmt.Errorf("unsupported xray protocol: %s", proto)
		}
		validTrans := map[string]bool{
			"tcp": true, "ws": true, "grpc": true, "httpupgrade": true, "xhttp": true, "mkcp": true,
		}
		if !validTrans[trans] {
			return fmt.Errorf("unsupported xray transport: %s", trans)
		}
		validSec := map[string]bool{"none": true, "tls": true, "reality": true}
		if !validSec[sec] {
			return fmt.Errorf("unsupported xray security: %s", sec)
		}
		if sec == "reality" && proto != "vless" {
			return errors.New("reality security in xray requires vless protocol")
		}
		if sec == "reality" && trans == "ws" {
			return errors.New("reality security in xray is incompatible with websocket")
		}
	case EngineSingBox:
		validProto := map[string]bool{
			"vless": true, "vmess": true, "trojan": true, "shadowsocks": true,
			"shadowtls": true, "hysteria": true, "hysteria2": true, "tuic": true,
			"anytls": true, "naive": true, "mieru": true, "wireguard": true,
			"socks": true, "http": true,
		}
		if !validProto[proto] {
			return fmt.Errorf("unsupported sing-box protocol: %s", proto)
		}
	}
	return nil
}

var validUsernameRegex = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,64}$`)

func validateBaseClients(clients []ClientProfile) error {
	for _, c := range clients {
		if !validUsernameRegex.MatchString(c.Username) {
			return fmt.Errorf("invalid username format: %s", c.Username)
		}
		if c.SpeedLimitKbps < 0 || c.MaxDevices < 0 || c.MaxIPs < 0 {
			return fmt.Errorf("negative limit for user: %s", c.Username)
		}
	}
	return nil
}

func writeAtomicFile(targetPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, ".nexus-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Chmod(perm); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, targetPath)
}

func GenerateWGKeyPair() (string, string, error) {
	curve := ecdh.X25519()
	priv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(priv.Bytes()),
		base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
		nil
}

type XrayAdapter struct {
	ConfigPath        string
	Port              int
	Transport         string
	Security          string
	RealityDest       string
	RealityServerName string
	RealityPrivateKey string
	RealityShortIDs   []string
}

func (x *XrayAdapter) Engine() EngineType  { return EngineXray }
func (x *XrayAdapter) SystemdUnit() string { return "xray.service" }

func (x *XrayAdapter) ValidateClients(clients []ClientProfile) error {
	trans := x.Transport
	if trans == "" {
		trans = "tcp"
	}
	sec := x.Security
	if sec == "" {
		sec = "none"
	}
	if err := ValidateTransportSecurity(EngineXray, "vless", trans, sec); err != nil {
		return err
	}
	if sec == "reality" && (strings.TrimSpace(x.RealityPrivateKey) == "" || strings.TrimSpace(x.RealityServerName) == "") {
		return errors.New("reality requires private_key and server_name")
	}
	if err := validateBaseClients(clients); err != nil {
		return err
	}
	for _, c := range clients {
		if c.Active && strings.TrimSpace(c.UUID) == "" {
			return fmt.Errorf("missing uuid for active xray client: %s", c.Username)
		}
	}
	return nil
}

func (x *XrayAdapter) RenderConfig(clients []ClientProfile) ([]byte, error) {
	if err := x.ValidateClients(clients); err != nil {
		return nil, err
	}
	vlessClients := make([]map[string]any, 0)
	vmessClients := make([]map[string]any, 0)
	trojanClients := make([]map[string]any, 0)
	ssClients := make([]map[string]any, 0)

	for _, c := range clients {
		if !c.Active {
			continue
		}
		vlessClients = append(vlessClients, map[string]any{
			"id":    c.UUID,
			"email": c.Username,
			"flow":  "xtls-rprx-vision",
		})
		vmessClients = append(vmessClients, map[string]any{
			"id":    c.UUID,
			"email": c.Username,
		})
		if c.Password != "" {
			trojanClients = append(trojanClients, map[string]any{
				"password": c.Password,
				"email":    c.Username,
			})
			ssClients = append(ssClients, map[string]any{
				"password": c.Password,
				"email":    c.Username,
				"method":   "2022-blake3-aes-128-gcm",
			})
		}
	}

	port := x.Port
	if port <= 0 {
		port = 443
	}
	trans := x.Transport
	if trans == "" {
		trans = "tcp"
	}
	sec := x.Security
	if sec == "" {
		sec = "none"
	}

	streamSettings := map[string]any{
		"network":  trans,
		"security": sec,
	}
	if sec == "reality" {
		dest := x.RealityDest
		if dest == "" {
			dest = x.RealityServerName + ":443"
		}
		shortIDs := x.RealityShortIDs
		if len(shortIDs) == 0 {
			shortIDs = []string{"01234567"}
		}
		streamSettings["realitySettings"] = map[string]any{
			"show":        false,
			"dest":        dest,
			"xver":        0,
			"serverNames": []string{x.RealityServerName},
			"privateKey":  x.RealityPrivateKey,
			"shortIds":    shortIDs,
		}
	}

	cfg := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"stats": map[string]any{},
		"policy": map[string]any{
			"levels": map[string]any{
				"0": map[string]any{
					"statsUserUplink":   true,
					"statsUserDownlink": true,
				},
			},
		},
		"inbounds": []any{
			map[string]any{
				"tag":      "nexus-vless-in",
				"port":     port,
				"protocol": "vless",
				"settings": map[string]any{
					"clients":    vlessClients,
					"decryption": "none",
				},
				"streamSettings": streamSettings,
			},
			map[string]any{
				"tag":      "nexus-vmess-in",
				"port":     port + 1,
				"protocol": "vmess",
				"settings": map[string]any{"clients": vmessClients},
			},
			map[string]any{
				"tag":      "nexus-trojan-in",
				"port":     port + 2,
				"protocol": "trojan",
				"settings": map[string]any{"clients": trojanClients},
			},
			map[string]any{
				"tag":      "nexus-ss2022-in",
				"port":     port + 3,
				"protocol": "shadowsocks",
				"settings": map[string]any{
					"method":   "2022-blake3-aes-128-gcm",
					"password": "nexus-server-ss2022-key",
					"network":  "tcp,udp",
				},
			},
		},
		"outbounds": []any{
			map[string]any{"tag": "direct", "protocol": "freedom"},
			map[string]any{"tag": "block", "protocol": "blackhole"},
		},
	}

	return json.MarshalIndent(cfg, "", "  ")
}

func (x *XrayAdapter) ApplyConfig(ctx context.Context, clients []ClientProfile) error {
	raw, err := x.RenderConfig(clients)
	if err != nil {
		return err
	}
	target := x.ConfigPath
	if target == "" {
		target = "/etc/xray/config.json"
	}
	prev, hadPrev := os.ReadFile(target)
	if err := writeAtomicFile(target, raw, 0o640); err != nil {
		return err
	}
	if _, err := exec.LookPath("xray"); err == nil {
		cmd := exec.CommandContext(ctx, "xray", "run", "-test", "-config", target)
		if out, err := cmd.CombinedOutput(); err != nil {
			if hadPrev == nil {
				_ = writeAtomicFile(target, prev, 0o640)
			}
			return fmt.Errorf("xray config validation failed (rolled back): %w (%s)", err, string(out))
		}
	}
	return nil
}

type SingBoxAdapter struct {
	ConfigPath string
	Hy2Port    int
	TUICPort   int
	AnyTLSPort int
}

func (s *SingBoxAdapter) Engine() EngineType  { return EngineSingBox }
func (s *SingBoxAdapter) SystemdUnit() string { return "sing-box.service" }

func (s *SingBoxAdapter) ValidateClients(clients []ClientProfile) error {
	if err := validateBaseClients(clients); err != nil {
		return err
	}
	for _, c := range clients {
		if c.Active && strings.TrimSpace(c.Password) == "" {
			return fmt.Errorf("missing password for active sing-box client: %s", c.Username)
		}
	}
	return nil
}

func (s *SingBoxAdapter) RenderConfig(clients []ClientProfile) ([]byte, error) {
	if err := s.ValidateClients(clients); err != nil {
		return nil, err
	}
	hy2Users := make([]map[string]any, 0)
	tuicUsers := make([]map[string]any, 0)
	anyTLSUsers := make([]map[string]any, 0)

	for _, c := range clients {
		if !c.Active {
			continue
		}
		u := map[string]any{
			"name":     c.Username,
			"password": c.Password,
		}
		if c.SpeedLimitKbps > 0 {
			mbps := c.SpeedLimitKbps / 1000
			if mbps < 1 {
				mbps = 1
			}
			u["up_mbps"] = mbps
			u["down_mbps"] = mbps
		}
		hy2Users = append(hy2Users, u)
		tuicUsers = append(tuicUsers, map[string]any{
			"name":     c.Username,
			"uuid":     c.UUID,
			"password": c.Password,
		})
		anyTLSUsers = append(anyTLSUsers, map[string]any{
			"name":     c.Username,
			"password": c.Password,
		})
	}

	hy2Port := s.Hy2Port
	if hy2Port <= 0 {
		hy2Port = 8443
	}
	tuicPort := s.TUICPort
	if tuicPort <= 0 {
		tuicPort = 8444
	}
	anyTLSPort := s.AnyTLSPort
	if anyTLSPort <= 0 {
		anyTLSPort = 8445
	}

	cfg := map[string]any{
		"log": map[string]any{"level": "warn"},
		"dns": map[string]any{
			"servers": []map[string]any{
				{"tag": "cloudflare", "address": "1.1.1.1"},
				{"tag": "local", "address": "223.5.5.5", "detour": "direct"},
			},
			"final": "cloudflare",
		},
		"inbounds": []any{
			map[string]any{
				"type":        "hysteria2",
				"tag":         "nexus-hy2-in",
				"listen":      "::",
				"listen_port": hy2Port,
				"users":       hy2Users,
			},
			map[string]any{
				"type":        "tuic",
				"tag":         "nexus-tuic-in",
				"listen":      "::",
				"listen_port": tuicPort,
				"users":       tuicUsers,
			},
			map[string]any{
				"type":        "anytls",
				"tag":         "nexus-anytls-in",
				"listen":      "::",
				"listen_port": anyTLSPort,
				"users":       anyTLSUsers,
			},
		},
		"outbounds": []any{
			map[string]any{"type": "direct", "tag": "direct"},
			map[string]any{"type": "block", "tag": "block"},
		},
		"route": map[string]any{
			"rules": []map[string]any{
				{"protocol": "bittorrent", "outbound": "block"},
			},
			"final": "direct",
		},
	}

	return json.MarshalIndent(cfg, "", "  ")
}

func (s *SingBoxAdapter) ApplyConfig(ctx context.Context, clients []ClientProfile) error {
	raw, err := s.RenderConfig(clients)
	if err != nil {
		return err
	}
	target := s.ConfigPath
	if target == "" {
		target = "/etc/sing-box/config.json"
	}
	prev, hadPrev := os.ReadFile(target)
	if err := writeAtomicFile(target, raw, 0o640); err != nil {
		return err
	}
	if _, err := exec.LookPath("sing-box"); err == nil {
		cmd := exec.CommandContext(ctx, "sing-box", "check", "-c", target)
		if out, err := cmd.CombinedOutput(); err != nil {
			if hadPrev == nil {
				_ = writeAtomicFile(target, prev, 0o640)
			}
			return fmt.Errorf("sing-box config validation failed (rolled back): %w (%s)", err, string(out))
		}
	}
	return nil
}

type WireGuardAdapter struct {
	EngineKind    EngineType
	InterfaceName string
	ServerPrivKey string
	ListenPort    int
	SubnetCIDR    string
}

func (w *WireGuardAdapter) Engine() EngineType {
	if w.EngineKind == EngineAmneziaWG {
		return EngineAmneziaWG
	}
	return EngineWG
}

func (w *WireGuardAdapter) SystemdUnit() string {
	iface := w.InterfaceName
	if iface == "" {
		if w.Engine() == EngineAmneziaWG {
			iface = "awg0"
		} else {
			iface = "wg0"
		}
	}
	if w.Engine() == EngineAmneziaWG {
		return fmt.Sprintf("awg-quick@%s.service", iface)
	}
	return fmt.Sprintf("wg-quick@%s.service", iface)
}

func (w *WireGuardAdapter) ValidateClients(clients []ClientProfile) error {
	if err := validateBaseClients(clients); err != nil {
		return err
	}
	for _, c := range clients {
		if !c.Active {
			continue
		}
		if strings.TrimSpace(c.WGPublicKey) == "" {
			return fmt.Errorf("missing wireguard public key for %s", c.Username)
		}
		if _, _, err := net.ParseCIDR(c.WGAssignedIP); err != nil {
			return fmt.Errorf("invalid wireguard allowed ip for %s: %s", c.Username, c.WGAssignedIP)
		}
	}
	return nil
}

func (w *WireGuardAdapter) RenderConfig(clients []ClientProfile) ([]byte, error) {
	if err := w.ValidateClients(clients); err != nil {
		return nil, err
	}
	port := w.ListenPort
	if port <= 0 {
		if w.Engine() == EngineAmneziaWG {
			port = 51821
		} else {
			port = 51820
		}
	}
	addr := w.SubnetCIDR
	if addr == "" {
		addr = "10.66.0.1/24"
	}

	var b strings.Builder
	b.WriteString("[Interface]\n")
	b.WriteString(fmt.Sprintf("Address = %s\n", addr))
	b.WriteString(fmt.Sprintf("ListenPort = %d\n", port))
	if w.ServerPrivKey != "" {
		b.WriteString(fmt.Sprintf("PrivateKey = %s\n", w.ServerPrivKey))
	}
	if w.Engine() == EngineAmneziaWG {
		b.WriteString("Jc = 4\nJmin = 40\nJmax = 70\nS1 = 0\nS2 = 0\nH1 = 1\nH2 = 2\nH3 = 3\nH4 = 4\n")
	}
	b.WriteString("\n")

	for _, c := range clients {
		if !c.Active {
			continue
		}
		b.WriteString(fmt.Sprintf("# user: %s\n", c.Username))
		b.WriteString("[Peer]\n")
		b.WriteString(fmt.Sprintf("PublicKey = %s\n", c.WGPublicKey))
		b.WriteString(fmt.Sprintf("AllowedIPs = %s\n\n", c.WGAssignedIP))
	}
	return []byte(b.String()), nil
}

func (w *WireGuardAdapter) ApplyConfig(_ context.Context, clients []ClientProfile) error {
	raw, err := w.RenderConfig(clients)
	if err != nil {
		return err
	}
	iface := w.InterfaceName
	if iface == "" {
		if w.Engine() == EngineAmneziaWG {
			iface = "awg0"
		} else {
			iface = "wg0"
		}
	}
	baseDir := "/etc/wireguard"
	if w.Engine() == EngineAmneziaWG {
		baseDir = "/etc/amnezia/amneziawg"
	}
	return writeAtomicFile(fmt.Sprintf("%s/%s.conf", baseDir, iface), raw, 0o600)
}

type OpenVPNAdapter struct {
	CCDDir string
}

func (o *OpenVPNAdapter) Engine() EngineType  { return EngineOpenVPN }
func (o *OpenVPNAdapter) SystemdUnit() string { return "openvpn@server.service" }

func (o *OpenVPNAdapter) ValidateClients(clients []ClientProfile) error {
	return validateBaseClients(clients)
}

func (o *OpenVPNAdapter) RenderConfig(clients []ClientProfile) ([]byte, error) {
	if err := o.ValidateClients(clients); err != nil {
		return nil, err
	}
	activeNames := make([]string, 0)
	for _, c := range clients {
		if c.Active {
			activeNames = append(activeNames, c.Username)
		}
	}
	return json.MarshalIndent(map[string]any{"active_openvpn_clients": activeNames}, "", "  ")
}

func (o *OpenVPNAdapter) ApplyConfig(_ context.Context, clients []ClientProfile) error {
	if err := o.ValidateClients(clients); err != nil {
		return err
	}
	dir := o.CCDDir
	if dir == "" {
		dir = "/etc/openvpn/ccd"
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	for _, c := range clients {
		ccdFile := filepath.Join(dir, c.Username)
		if !c.Active {
			if err := writeAtomicFile(ccdFile, []byte("disable\n"), 0o640); err != nil {
				return err
			}
		} else {
			if _, err := os.Stat(ccdFile); errors.Is(err, os.ErrNotExist) {
				if err := writeAtomicFile(ccdFile, []byte("# nexus managed client\n"), 0o640); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type IPsecAdapter struct {
	SecretsPath string
}

func (i *IPsecAdapter) Engine() EngineType  { return EngineIPsec }
func (i *IPsecAdapter) SystemdUnit() string { return "strongswan-starter.service" }

func (i *IPsecAdapter) ValidateClients(clients []ClientProfile) error {
	if err := validateBaseClients(clients); err != nil {
		return err
	}
	for _, c := range clients {
		if c.Active && strings.TrimSpace(c.Password) == "" {
			return fmt.Errorf("missing secret for active ipsec user: %s", c.Username)
		}
	}
	return nil
}

func (i *IPsecAdapter) RenderConfig(clients []ClientProfile) ([]byte, error) {
	if err := i.ValidateClients(clients); err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("# Managed by NEXUS VPN Agent\n")
	for _, c := range clients {
		if !c.Active {
			continue
		}
		cleanPass := strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' || r == '"' {
				return -1
			}
			return r
		}, c.Password)
		b.WriteString(fmt.Sprintf("%s : EAP \"%s\"\n", c.Username, cleanPass))
	}
	return []byte(b.String()), nil
}

func (i *IPsecAdapter) ApplyConfig(_ context.Context, clients []ClientProfile) error {
	raw, err := i.RenderConfig(clients)
	if err != nil {
		return err
	}
	target := i.SecretsPath
	if target == "" {
		target = "/etc/ipsec.d/nexus.secrets"
	}
	return writeAtomicFile(target, raw, 0o600)
}