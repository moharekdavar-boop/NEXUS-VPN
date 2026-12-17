package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"nexus-vpn/internal/protocols"
	"nexus-vpn/internal/security"
)

var allowedUnits = map[string]bool{
	"xray.service":               true,
	"sing-box.service":           true,
	"wg-quick@wg0.service":         true,
	"awg-quick@awg0.service":       true,
	"openvpn@server.service":     true,
	"strongswan-starter.service": true,
}

func runSystemctl(ctx context.Context, action, unit string) error {
	if !allowedUnits[unit] {
		return errors.New("unit not allowed")
	}
	if action != "status" && action != "restart" {
		return errors.New("action not allowed")
	}
	cmd := exec.CommandContext(ctx, "systemctl", action, unit)
	out, err := cmd.CombinedOutput()
	if err != nil {
		log.Printf("systemctl %s %s failed: %v (%s)", action, unit, err, string(out))
		return err
	}
	return nil
}

func getAdapter(engine protocols.EngineType) (protocols.EngineAdapter, error) {
	switch engine {
	case protocols.EngineXray:
		return &protocols.XrayAdapter{}, nil
	case protocols.EngineSingBox:
		return &protocols.SingBoxAdapter{}, nil
	case protocols.EngineWG:
		return &protocols.WireGuardAdapter{EngineKind: protocols.EngineWG, InterfaceName: "wg0"}, nil
	case protocols.EngineAmneziaWG:
		return &protocols.WireGuardAdapter{EngineKind: protocols.EngineAmneziaWG, InterfaceName: "awg0"}, nil
	case protocols.EngineOpenVPN:
		return &protocols.OpenVPNAdapter{}, nil
	case protocols.EngineIPsec:
		return &protocols.IPsecAdapter{}, nil
	default:
		return nil, errors.New("unsupported engine")
	}
}

func main() {
	port := os.Getenv("AGENT_PORT")
	if port == "" {
		port = "9090"
	}
	token := os.Getenv("AGENT_SHARED_TOKEN")
	if len(token) < 24 {
		log.Fatal("AGENT_SHARED_TOKEN must be at least 24 characters")
	}

	tlsCfg, err := security.BuildMTLSServerConfig(
		os.Getenv("TLS_CERT_FILE"),
		os.Getenv("TLS_KEY_FILE"),
		os.Getenv("TLS_CA_FILE"),
	)
	if err != nil {
		log.Fatalf("mTLS configuration error: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"agent-ok"}`))
	})

	mux.HandleFunc("/api/v1/agent/metrics", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Agent-Token")), []byte(token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(protocols.CollectNodeMetrics())
	})

	mux.HandleFunc("/api/v1/agent/service", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Agent-Token")), []byte(token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Action string `json:"action"`
			Unit   string `json:"unit"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || runSystemctl(r.Context(), req.Action, req.Unit) != nil {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"operation rejected"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	mux.HandleFunc("/api/v1/agent/sync", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Agent-Token")), []byte(token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Engine         protocols.EngineType      `json:"engine"`
			Clients        []protocols.ClientProfile `json:"clients"`
			RestartService bool                      `json:"restart_service"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		adapter, err := getAdapter(req.Engine)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"unsupported engine"}`))
			return
		}
		if err := adapter.ApplyConfig(r.Context(), req.Clients); err != nil {
			log.Printf("sync failed for %s: %v", req.Engine, err)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"failed to apply config"}`))
			return
		}
		if req.RestartService {
			if _, err := exec.LookPath("systemctl"); err == nil {
				_ = runSystemctl(r.Context(), "restart", adapter.SystemdUnit())
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"synced":true}`))
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{
		Addr:      ":" + port,
		Handler:   mux,
		TLSConfig: tlsCfg,
	}
	go func() {
		if tlsCfg != nil {
			log.Printf("NEXUS agent listening with mTLS on :%s", port)
			if err := srv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatalf("agent tls error: %v", err)
			}
		} else {
			log.Printf("NEXUS agent listening on :%s", port)
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatalf("agent error: %v", err)
			}
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}