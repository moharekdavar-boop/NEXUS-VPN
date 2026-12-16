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
)

// لیست سفید سرویس‌های مجاز روی سرور
var allowedUnits = map[string]bool{
	"xray.service":       true,
	"sing-box.service":   true,
	"wg-quick@wg0.service": true,
	"openvpn@server.service": true,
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

func main() {
	port := os.Getenv("AGENT_PORT")
	if port == "" {
		port = "9090"
	}
	token := os.Getenv("AGENT_SHARED_TOKEN")
	if len(token) < 24 {
		log.Fatal("AGENT_SHARED_TOKEN must be at least 24 characters")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"agent-ok"}`))
	})

	mux.HandleFunc("/api/v1/agent/service", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		auth := r.Header.Get("X-Agent-Token")
		if subtle.ConstantTimeCompare([]byte(auth), []byte(token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		var req struct {
			Action string `json:"action"` // status | restart
			Unit   string `json:"unit"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := runSystemctl(r.Context(), req.Action, req.Unit); err != nil {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"operation rejected"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{Addr: ":" + port, Handler: mux}
	go func() {
		log.Printf("NEXUS agent listening on :%s", port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("agent error: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}