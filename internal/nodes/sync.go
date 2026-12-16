package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"nexus-vpn/internal/protocols"
)

type Node struct {
	ID              uuid.UUID  `json:"id"`
	Name            string     `json:"name"`
	Host            string     `json:"host"`
	AgentURL        string     `json:"agent_url"`
	Region          string     `json:"region"`
	Status          string     `json:"status"`
	ConfigRevision  int64      `json:"config_revision"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at,omitempty"`
	IsActive        bool       `json:"is_active"`
}

type SyncRequest struct {
	Engine         protocols.EngineType      `json:"engine"`
	Clients        []protocols.ClientProfile `json:"clients"`
	RestartService bool                      `json:"restart_service"`
}

type Manager struct {
	db         *pgxpool.Pool
	httpClient *http.Client
	agentToken string
}

func NewManager(db *pgxpool.Pool, agentToken string) *Manager {
	return &Manager{
		db:         db,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		agentToken: agentToken,
	}
}

func (m *Manager) CreateNode(ctx context.Context, name, host, agentURL, region string) (Node, error) {
	var n Node
	cleanURL := strings.TrimRight(strings.TrimSpace(agentURL), "/")
	if cleanURL == "" {
		return n, errors.New("agent_url is required")
	}

	err := m.db.QueryRow(ctx, `
		INSERT INTO nodes (name, host, agent_url, region, status, is_active)
		VALUES ($1, $2, $3, $4, 'online', TRUE)
		RETURNING id, name, host, agent_url, COALESCE(region, ''), status, config_revision, last_heartbeat_at, is_active
	`, name, host, cleanURL, region).Scan(
		&n.ID, &n.Name, &n.Host, &n.AgentURL, &n.Region, &n.Status, &n.ConfigRevision, &n.LastHeartbeatAt, &n.IsActive,
	)
	return n, err
}

func (m *Manager) ListNodes(ctx context.Context) ([]Node, error) {
	rows, err := m.db.Query(ctx, `
		SELECT id, name, host, agent_url, COALESCE(region, ''), status, config_revision, last_heartbeat_at, is_active
		FROM nodes ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Node
	for rows.Next() {
		var n Node
		if err := rows.Scan(&n.ID, &n.Name, &n.Host, &n.AgentURL, &n.Region, &n.Status, &n.ConfigRevision, &n.LastHeartbeatAt, &n.IsActive); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// دریافت کاربران فعال از دیتابیس برای ارسال به Agent
func (m *Manager) loadActiveClients(ctx context.Context) ([]protocols.ClientProfile, error) {
	rows, err := m.db.Query(ctx, `
		SELECT u.username, s.client_uuid::text, s.client_password, s.speed_limit_kbps, s.max_devices, s.expires_at,
		       (s.status = 'active' AND u.status = 'active' AND s.expires_at > NOW() AND (s.traffic_limit_bytes IS NULL OR s.traffic_used_bytes < s.traffic_limit_bytes)) AS is_effective_active
		FROM subscriptions s
		JOIN users u ON s.user_id = u.id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var clients []protocols.ClientProfile
	for rows.Next() {
		var c protocols.ClientProfile
		if err := rows.Scan(&c.Username, &c.UUID, &c.Password, &c.SpeedLimitKbps, &c.MaxDevices, &c.ExpiresAt, &c.Active); err != nil {
			return nil, err
		}
		clients = append(clients, c)
	}
	return clients, rows.Err()
}

// ارسال لیست کاربران به یک موتور خاص روی نود مشخص
func (m *Manager) SyncNodeEngine(ctx context.Context, nodeID uuid.UUID, engine protocols.EngineType, restart bool) error {
	var agentURL string
	var revision int64
	var isActive bool

	err := m.db.QueryRow(ctx, `
		SELECT agent_url, config_revision, is_active FROM nodes WHERE id = $1
	`, nodeID).Scan(&agentURL, &revision, &isActive)
	if err != nil {
		return fmt.Errorf("node not found: %w", err)
	}
	if !isActive {
		return errors.New("node is disabled")
	}

	clients, err := m.loadActiveClients(ctx)
	if err != nil {
		return fmt.Errorf("load clients failed: %w", err)
	}

	payload, err := json.Marshal(SyncRequest{
		Engine:         engine,
		Clients:        clients,
		RestartService: restart,
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(agentURL, "/")+"/api/v1/agent/sync", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Token", m.agentToken)

	resp, err := m.httpClient.Do(req)
	if err != nil {
		_, _ = m.db.Exec(ctx, `UPDATE nodes SET status = 'offline' WHERE id = $1`, nodeID)
		return fmt.Errorf("agent unreachable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("agent returned status %d", resp.StatusCode)
	}

	_, err = m.db.Exec(ctx, `
		UPDATE nodes
		SET status = 'online', last_heartbeat_at = NOW(), config_revision = $1
		WHERE id = $2
	`, revision+1, nodeID)
	return err
}

// زمان‌بند پس‌زمینه برای به‌روزرسانی وضعیت اشتراک‌های منقضی یا تمام‌شده از نظر حجم
func (m *Manager) RunExpirationWorker(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 1 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, err := m.db.Exec(ctx, `
				UPDATE subscriptions
				SET status = 'expired'
				WHERE status = 'active' AND expires_at <= NOW()
			`)
			if err != nil {
				log.Printf("expire worker error: %v", err)
			}

			_, err = m.db.Exec(ctx, `
				UPDATE subscriptions
				SET status = 'depleted'
				WHERE status = 'active' AND traffic_limit_bytes IS NOT NULL AND traffic_used_bytes >= traffic_limit_bytes
			`)
			if err != nil {
				log.Printf("deplete worker error: %v", err)
			}
		}
	}
}