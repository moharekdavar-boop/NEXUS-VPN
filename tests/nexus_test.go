package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"nexus-vpn/internal/protocols"
	"nexus-vpn/internal/security"
)

func TestEncryptDecryptAtRest(t *testing.T) {
	secret := "super-secret-key-for-nexus-2026"
	plain := "wg-private-key-sample-12345"

	enc, err := security.EncryptAtRest(plain, secret)
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	if enc == plain {
		t.Fatal("encrypted value must differ from plaintext")
	}
	dec, err := security.DecryptAtRest(enc, secret)
	if err != nil {
		t.Fatalf("decrypt failed: %v", err)
	}
	if dec != plain {
		t.Fatalf("expected %q, got %q", plain, dec)
	}
}

func TestValidateTransportSecurity(t *testing.T) {
	if err := protocols.ValidateTransportSecurity(protocols.EngineXray, "vless", "tcp", "reality"); err != nil {
		t.Fatalf("expected valid vless+tcp+reality, got: %v", err)
	}
	if err := protocols.ValidateTransportSecurity(protocols.EngineXray, "vmess", "tcp", "reality"); err == nil {
		t.Fatal("expected error when reality is used with vmess")
	}
	if err := protocols.ValidateTransportSecurity(protocols.EngineXray, "vless", "ws", "reality"); err == nil {
		t.Fatal("expected error when reality is used with ws")
	}
}

func TestXrayAndSingBoxRenderConfig(t *testing.T) {
	clients := []protocols.ClientProfile{
		{
			Username:       "client001",
			UUID:           "11111111-1111-1111-1111-111111111111",
			Password:       "secret-pass-001",
			SpeedLimitKbps: 30000,
			MaxDevices:     2,
			ExpiresAt:      time.Now().Add(24 * time.Hour),
			Active:         true,
		},
	}

	tmpDir := t.TempDir()
	xa := &protocols.XrayAdapter{
		ConfigPath:        filepath.Join(tmpDir, "xray.json"),
		Port:              443,
		Transport:         "tcp",
		Security:          "reality",
		RealityServerName: "www.cloudflare.com",
		RealityPrivateKey: "test-private-key",
		RealityShortIDs:   []string{"a1b2c3d4"},
	}
	rawXray, err := xa.RenderConfig(clients)
	if err != nil {
		t.Fatalf("xray render failed: %v", err)
	}
	if !bytes.Contains(rawXray, []byte("client001")) {
		t.Fatal("expected client001 in rendered xray config")
	}
	if err := xa.ApplyConfig(context.Background(), clients); err != nil {
		t.Fatalf("xray apply failed: %v", err)
	}

	sb := &protocols.SingBoxAdapter{
		ConfigPath: filepath.Join(tmpDir, "singbox.json"),
		Hy2Port:    8443,
		TUICPort:   8444,
	}
	rawSB, err := sb.RenderConfig(clients)
	if err != nil {
		t.Fatalf("singbox render failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawSB, &parsed); err != nil {
		t.Fatalf("invalid json from singbox adapter: %v", err)
	}
	if err := sb.ApplyConfig(context.Background(), clients); err != nil {
		t.Fatalf("singbox apply failed: %v", err)
	}
}