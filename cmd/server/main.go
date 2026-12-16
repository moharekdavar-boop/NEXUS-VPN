package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"

	"nexus-vpn/internal/billing"
	"nexus-vpn/internal/nodes"
	"nexus-vpn/internal/protocols"
)

type Config struct {
	Port        string
	DatabaseURL string
	JWTSecret   string
	AgentToken  string
}

func loadConfig() Config {
	port := os.Getenv("NEXUS_PORT")
	if port == "" {
		port = "8080"
	}
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	jwtSecret := os.Getenv("JWT_SECRET")
	if len(jwtSecret) < 24 {
		log.Fatal("JWT_SECRET must be at least 24 characters")
	}
	agentToken := os.Getenv("AGENT_SHARED_TOKEN")
	if len(agentToken) < 24 {
		log.Fatal("AGENT_SHARED_TOKEN must be at least 24 characters")
	}
	return Config{
		Port:        port,
		DatabaseURL: dbURL,
		JWTSecret:   jwtSecret,
		AgentToken:  agentToken,
	}
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 2, 64*1024, 4, 32)
	return fmt.Sprintf("%s:%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}

type Server struct {
	cfg        Config
	db         *pgxpool.Pool
	http       *http.Client
	nodeMgr    *nodes.Manager
	billingSvc *billing.Service
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if len(authHeader) < 8 || authHeader[:7] != "Bearer " {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		tokenStr := authHeader[7:]
		token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (any, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, errors.New("unexpected signing method")
			}
			return []byte(s.cfg.JWTSecret), nil
		})
		if err != nil || !token.Valid {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
			return
		}
		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid claims"})
			return
		}
		ctx := context.WithValue(r.Context(), "role", claims["role"])
		ctx = context.WithValue(ctx, "sub", claims["sub"])
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Username == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}

	var id, roleCode, passwordHash string
	var totpSecret *string
	var totpEnabled bool
	err := s.db.QueryRow(r.Context(), `
		SELECT a.id, r.code, a.password_hash, a.totp_secret_enc, a.totp_enabled
		FROM admins a JOIN roles r ON a.role_id = r.id
		WHERE a.username = $1 AND a.status = 'active'
	`, req.Username).Scan(&id, &roleCode, &passwordHash, &totpSecret, &totpEnabled)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	parts := splitHash(passwordHash)
	if len(parts) != 2 {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "corrupt hash"})
		return
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[0])
	expectedHash, err2 := base64.RawStdEncoding.DecodeString(parts[1])
	if err1 != nil || err2 != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "decode error"})
		return
	}
	actualHash := argon2.IDKey([]byte(req.Password), salt, 2, 64*1024, 4, uint32(len(expectedHash)))
	if !constantTimeEqual(actualHash, expectedHash) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	if totpEnabled && totpSecret != nil && *totpSecret != "" {
		if !totp.Validate(req.TOTPCode, *totpSecret) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid totp code"})
			return
		}
	}

	jwtToken := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":  id,
		"role": roleCode,
		"exp":  time.Now().Add(12 * time.Hour).Unix(),
	})
	signed, err := jwtToken.SignedString([]byte(s.cfg.JWTSecret))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "token error"})
		return
	}

	_, _ = s.db.Exec(r.Context(), `UPDATE admins SET last_login_at = NOW() WHERE id = $1`, id)
	writeJSON(w, http.StatusOK, map[string]any{"token": signed, "role": roleCode})
}

func splitHash(h string) []string {
	for i := 0; i < len(h); i++ {
		if h[i] == ':' {
			return []string{h[:i], h[i+1:]}
		}
	}
	return nil
}

func constantTimeEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func (s *Server) handleCreateUserAndSub(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username     string  `json:"username"`
		Password     string  `json:"password"`
		DurationDays int     `json:"duration_days"`
		TrafficGB    float64 `json:"traffic_gb"`
		SpeedKbps    int64   `json:"speed_kbps"`
		MaxDevices   int     `json:"max_devices"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Username == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username and password required"})
		return
	}
	if req.DurationDays <= 0 {
		req.DurationDays = 30
	}
	if req.MaxDevices <= 0 {
		req.MaxDevices = 2
	}

	pwHash, err := hashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "hash failed"})
		return
	}

	var trafficLimit *int64
	if req.TrafficGB > 0 {
		val := int64(req.TrafficGB * 1024 * 1024 * 1024)
		trafficLimit = &val
	}

	userID := uuid.New()
	subID := uuid.New()
	clientUUID := uuid.New()
	subToken := uuid.New().String() + uuid.New().String()[:12]
	expiresAt := time.Now().AddDate(0, 0, req.DurationDays)

	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "db tx error"})
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if _, err := tx.Exec(r.Context(), `
		INSERT INTO users (id, username, password_hash, status) VALUES ($1, $2, $3, 'active')
	`, userID, req.Username, pwHash); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "username already exists or db error"})
		return
	}

	if _, err := tx.Exec(r.Context(), `
		INSERT INTO subscriptions (id, user_id, sub_token, client_uuid, client_password, expires_at, traffic_limit_bytes, speed_limit_kbps, max_devices, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'active')
	`, subID, userID, subToken, clientUUID, req.Password, expiresAt, trafficLimit, req.SpeedKbps, req.MaxDevices); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "subscription create failed"})
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "commit failed"})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"user_id":         userID,
		"subscription_id": subID,
		"sub_token":       subToken,
		"client_uuid":     clientUUID,
		"expires_at":      expiresAt,
	})
}

func (s *Server) handlePurchasePlan(w http.ResponseWriter, r *http.Request) {
	subStr, _ := r.Context().Value("sub").(string)
	buyerID, err := uuid.Parse(subStr)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid subject"})
		return
	}

	var req struct {
		PlanID         string `json:"plan_id"`
		Username       string `json:"username"`
		Password       string `json:"password"`
		DiscountCode   string `json:"discount_code"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	planID, err := uuid.Parse(req.PlanID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid plan_id"})
		return
	}

	res, err := s.billingSvc.PurchasePlanWithWallet(r.Context(), buyerID, planID, req.Username, req.Password, req.DiscountCode, req.IdempotencyKey)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleGatewayCallback(w http.ResponseWriter, r *http.Request) {
	gateway := chi.URLParam(r, "gateway")
	var req struct {
		ExternalRef string  `json:"external_ref"`
		OwnerType   string  `json:"owner_type"`
		OwnerID     string  `json:"owner_id"`
		Amount      float64 `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid callback payload"})
		return
	}
	oid, err := uuid.Parse(req.OwnerID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid owner_id"})
		return
	}
	newBal, err := s.billingSvc.ProcessPaymentCallback(r.Context(), gateway, req.ExternalRef, req.OwnerType, oid, req.Amount)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "verified", "balance": newBal})
}

func (s *Server) handleUsageReport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SubscriptionID string `json:"subscription_id"`
		NodeID         string `json:"node_id"`
		ProtocolCode   string `json:"protocol_code"`
		DeltaBytes     int64  `json:"delta_bytes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DeltaBytes <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid subscription_id and positive delta_bytes required"})
		return
	}
	subID, err := uuid.Parse(req.SubscriptionID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid subscription_id"})
		return
	}

	var nodeUUID *uuid.UUID
	if req.NodeID != "" {
		if parsed, err := uuid.Parse(req.NodeID); err == nil {
			nodeUUID = &parsed
		}
	}

	var usedBytes int64
	var limitBytes *int64
	err = s.db.QueryRow(r.Context(), `
		UPDATE subscriptions
		SET traffic_used_bytes = traffic_used_bytes + $1,
		    download_used_bytes = download_used_bytes + $1
		WHERE id = $2
		RETURNING traffic_used_bytes, traffic_limit_bytes
	`, req.DeltaBytes, subID).Scan(&usedBytes, &limitBytes)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}

	_, _ = s.db.Exec(r.Context(), `
		INSERT INTO usage_snapshots (subscription_id, node_id, protocol_code, delta_bytes)
		VALUES ($1, $2, $3, $4)
	`, subID, nodeUUID, req.ProtocolCode, req.DeltaBytes)

	alertNearLimit := false
	if limitBytes != nil && *limitBytes > 0 {
		if usedBytes >= *limitBytes {
			_, _ = s.db.Exec(r.Context(), `UPDATE subscriptions SET status = 'depleted' WHERE id = $1 AND status = 'active'`, subID)
		} else if float64(usedBytes)/float64(*limitBytes) >= 0.85 {
			alertNearLimit = true
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"used_bytes":       usedBytes,
		"alert_near_limit": alertNearLimit,
	})
}

func (s *Server) handleSubscription(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "json"
	}

	var username, status string
	var clientUUID uuid.UUID
	var clientPass string
	var usedBytes int64
	var limitBytes *int64
	var expiresAt time.Time

	err := s.db.QueryRow(r.Context(), `
		SELECT u.username, s.status, s.client_uuid, s.client_password, s.traffic_used_bytes, s.traffic_limit_bytes, s.expires_at
		FROM subscriptions s JOIN users u ON s.user_id = u.id
		WHERE s.sub_token = $1
	`, token).Scan(&username, &status, &clientUUID, &clientPass, &usedBytes, &limitBytes, &expiresAt)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}

	limitVal := int64(0)
	if limitBytes != nil {
		limitVal = *limitBytes
	}
	w.Header().Set("Subscription-Userinfo", fmt.Sprintf("upload=0; download=%d; total=%d; expire=%d", usedBytes, limitVal, expiresAt.Unix()))

	switch format {
	case "base64":
		rawLink := fmt.Sprintf("vless://%s@127.0.0.1:443?encryption=none&security=none#%s", clientUUID.String(), username)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte(rawLink))))
	case "clash":
		w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
		_, _ = fmt.Fprintf(w, "proxies:\n  - name: \"%s\"\n    type: vless\n    server: 127.0.0.1\n    port: 443\n    uuid: %s\n", username, clientUUID.String())
	case "singbox":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"outbounds": []map[string]any{
				{
					"type":        "vless",
					"tag":         "nexus-out",
					"server":      "127.0.0.1",
					"server_port": 443,
					"uuid":        clientUUID.String(),
				},
			},
		})
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"profile":    "NEXUS VPN",
			"user":       username,
			"status":     status,
			"uuid":       clientUUID,
			"password":   clientPass,
			"used_bytes": usedBytes,
			"expires_at": expiresAt,
		})
	}
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	list, err := s.nodeMgr.ListNodes(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list nodes"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": list})
}

func (s *Server) handleCreateNode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Host     string `json:"host"`
		AgentURL string `json:"agent_url"`
		Region   string `json:"region"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" || req.AgentURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name and agent_url are required"})
		return
	}
	n, err := s.nodeMgr.CreateNode(r.Context(), req.Name, req.Host, req.AgentURL, req.Region)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create node"})
		return
	}
	writeJSON(w, http.StatusCreated, n)
}

func (s *Server) handleSyncNode(w http.ResponseWriter, r *http.Request) {
	nodeID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid node id"})
		return
	}
	var req struct {
		Engine         protocols.EngineType `json:"engine"`
		RestartService bool                 `json:"restart_service"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Engine == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "engine is required"})
		return
	}
	if err := s.nodeMgr.SyncNodeEngine(r.Context(), nodeID, req.Engine, req.RestartService); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "synced"})
}

func (s *Server) handleListPlans(w http.ResponseWriter, r *http.Request) {
	list, err := s.billingSvc.ListPlans(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list plans"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": list})
}

func (s *Server) handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	var p billing.Plan
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid plan payload"})
		return
	}
	created, err := s.billingSvc.CreatePlan(r.Context(), p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleCreateReseller(w http.ResponseWriter, r *http.Request) {
	var res billing.Reseller
	if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid reseller payload"})
		return
	}
	created, err := s.billingSvc.CreateReseller(r.Context(), res)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleWalletAdjust(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OwnerType      string  `json:"owner_type"`
		OwnerID        string  `json:"owner_id"`
		Currency       string  `json:"currency"`
		EntryType      string  `json:"entry_type"`
		Amount         float64 `json:"amount"`
		IdempotencyKey string  `json:"idempotency_key"`
		Description    string  `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid wallet request"})
		return
	}
	oid, err := uuid.Parse(req.OwnerID)
	if err != nil || req.IdempotencyKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid owner_id and idempotency_key required"})
		return
	}
	walletID, err := s.billingSvc.EnsureWallet(r.Context(), req.OwnerType, oid, req.Currency)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "wallet init failed"})
		return
	}
	newBal, err := s.billingSvc.ApplyWalletEntry(r.Context(), walletID, req.EntryType, req.Amount, req.IdempotencyKey, "manual_api", oid.String(), req.Description)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"balance": newBal})
}

func (s *Server) handleWalletBalance(w http.ResponseWriter, r *http.Request) {
	ownerType := r.URL.Query().Get("owner_type")
	ownerIDStr := r.URL.Query().Get("owner_id")
	currency := r.URL.Query().Get("currency")

	oid, err := uuid.Parse(ownerIDStr)
	if err != nil || ownerType == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "owner_type and valid owner_id required"})
		return
	}
	bal, err := s.billingSvc.GetBalance(r.Context(), ownerType, oid, currency)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read balance"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"balance": bal, "currency": currency})
}

func (s *Server) handleStatsOverview(w http.ResponseWriter, r *http.Request) {
	var totalUsers, activeSubs, totalNodes, totalUsedBytes int64
	_ = s.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM users`).Scan(&totalUsers)
	_ = s.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM subscriptions WHERE status = 'active'`).Scan(&activeSubs)
	_ = s.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM nodes WHERE is_active = TRUE`).Scan(&totalNodes)
	_ = s.db.QueryRow(r.Context(), `SELECT COALESCE(SUM(traffic_used_bytes), 0) FROM subscriptions`).Scan(&totalUsedBytes)

	writeJSON(w, http.StatusOK, map[string]any{
		"total_users":      totalUsers,
		"active_subs":      activeSubs,
		"total_nodes":      totalNodes,
		"total_used_bytes": totalUsedBytes,
	})
}

func main() {
	cfg := loadConfig()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("db connect failed: %v", err)
	}
	defer pool.Close()

	nodeMgr := nodes.NewManager(pool, cfg.AgentToken)
	go nodeMgr.RunExpirationWorker(ctx, time.Minute)

	billingSvc := billing.NewService(pool)

	srv := &Server{
		cfg:        cfg,
		db:         pool,
		http:       &http.Client{Timeout: 8 * time.Second},
		nodeMgr:    nodeMgr,
		billingSvc: billingSvc,
	}

	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(15 * time.Second))

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Post("/api/v1/auth/login", srv.handleLogin)
	r.Post("/api/v1/billing/callbacks/{gateway}", srv.handleGatewayCallback)
	r.Get("/sub/{token}", srv.handleSubscription)

	r.Group(func(pr chi.Router) {
		pr.Use(srv.authMiddleware)
		pr.Get("/api/v1/stats/overview", srv.handleStatsOverview)
		pr.Post("/api/v1/users", srv.handleCreateUserAndSub)
		pr.Post("/api/v1/subscriptions/purchase", srv.handlePurchasePlan)
		pr.Post("/api/v1/usage/report", srv.handleUsageReport)

		pr.Get("/api/v1/nodes", srv.handleListNodes)
		pr.Post("/api/v1/nodes", srv.handleCreateNode)
		pr.Post("/api/v1/nodes/{id}/sync", srv.handleSyncNode)

		pr.Get("/api/v1/plans", srv.handleListPlans)
		pr.Post("/api/v1/plans", srv.handleCreatePlan)
		pr.Post("/api/v1/resellers", srv.handleCreateReseller)
		pr.Post("/api/v1/wallets/adjust", srv.handleWalletAdjust)
		pr.Get("/api/v1/wallets/balance", srv.handleWalletBalance)
	})

	httpSrv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: r,
	}

	go func() {
		log.Printf("NEXUS backend listening on :%s", cfg.Port)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}