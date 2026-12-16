package billing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Plan struct {
	ID            uuid.UUID `json:"id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	PlanType      string    `json:"plan_type"`
	Price         float64   `json:"price"`
	TrafficBytes  *int64    `json:"traffic_bytes,omitempty"`
	DurationDays  int       `json:"duration_days"`
	UploadLimit   int64     `json:"upload_limit_kbps"`
	DownloadLimit int64     `json:"download_limit_kbps"`
	MaxDevices    int       `json:"max_devices"`
	MaxIPs        int       `json:"max_ips"`
	IsActive      bool      `json:"is_active"`
}

type Reseller struct {
	ID               uuid.UUID  `json:"id"`
	AdminID          uuid.UUID  `json:"admin_id"`
	ParentResellerID *uuid.UUID `json:"parent_reseller_id,omitempty"`
	LevelDepth       int        `json:"level_depth"`
	CreditLimit      float64    `json:"credit_limit"`
	AllowSubResellers bool      `json:"allow_sub_resellers"`
	MaxSubDepth      int        `json:"max_sub_depth"`
	MaxCustomers     int        `json:"max_customers"`
	CommissionPct    float64    `json:"commission_percent"`
	Status           string     `json:"status"`
}

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

// اطمینان از وجود کیف پول برای مالک مشخص و برگرداندن شناسه آن
func (s *Service) EnsureWallet(ctx context.Context, ownerType string, ownerID uuid.UUID, currency string) (uuid.UUID, error) {
	if currency == "" {
		currency = "IRR"
	}
	var walletID uuid.UUID
	err := s.db.QueryRow(ctx, `
		INSERT INTO wallets (owner_type, owner_id, currency, cached_balance)
		VALUES ($1, $2, $3, 0)
		ON CONFLICT (owner_type, owner_id, currency)
		DO UPDATE SET updated_at = NOW()
		RETURNING id
	`, ownerType, ownerID, currency).Scan(&walletID)
	return walletID, err
}

// ثبت تراکنش تغییرناپذیر با قفل ردیفی و کلید یکتای idempotency
func (s *Service) ApplyWalletEntry(ctx context.Context, walletID uuid.UUID, entryType string, amount float64, idempotencyKey, refType, refID, desc string) (float64, error) {
	if amount <= 0 {
		return 0, errors.New("amount must be positive")
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var balanceBefore float64
	err = tx.QueryRow(ctx, `SELECT cached_balance FROM wallets WHERE id = $1 FOR UPDATE`, walletID).Scan(&balanceBefore)
	if err != nil {
		return 0, err
	}

	var balanceAfter float64
	switch entryType {
	case "credit":
		balanceAfter = balanceBefore + amount
	case "debit":
		if balanceBefore < amount {
			return 0, errors.New("insufficient wallet balance")
		}
		balanceAfter = balanceBefore - amount
	default:
		return 0, errors.New("invalid entry type")
	}

	txID := uuid.New()
	trackingCode := fmt.Sprintf("NX-%d-%s", time.Now().Unix(), txID.String()[:8])

	if _, err := tx.Exec(ctx, `
		INSERT INTO transactions (id, tracking_code, idempotency_key, status)
		VALUES ($1, $2, $3, 'completed')
	`, txID, trackingCode, idempotencyKey); err != nil {
		return 0, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO wallet_entries (wallet_id, transaction_id, entry_type, amount, balance_before, balance_after, reference_type, reference_id, description)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, walletID, txID, entryType, amount, balanceBefore, balanceAfter, refType, refID, desc); err != nil {
		return 0, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE wallets SET cached_balance = $1, updated_at = NOW() WHERE id = $2
	`, balanceAfter, walletID); err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return balanceAfter, nil
}

func (s *Service) GetBalance(ctx context.Context, ownerType string, ownerID uuid.UUID, currency string) (float64, error) {
	if currency == "" {
		currency = "IRR"
	}
	var bal float64
	err := s.db.QueryRow(ctx, `
		SELECT cached_balance FROM wallets WHERE owner_type = $1 AND owner_id = $2 AND currency = $3
	`, ownerType, ownerID, currency).Scan(&bal)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return bal, err
}

func (s *Service) CreatePlan(ctx context.Context, p Plan) (Plan, error) {
	if strings.TrimSpace(p.Code) == "" || strings.TrimSpace(p.Name) == "" {
		return p, errors.New("code and name are required")
	}
	if p.PlanType == "" {
		p.PlanType = "public"
	}
	if p.DurationDays <= 0 {
		p.DurationDays = 30
	}
	if p.MaxDevices <= 0 {
		p.MaxDevices = 2
	}
	if p.MaxIPs <= 0 {
		p.MaxIPs = 2
	}

	err := s.db.QueryRow(ctx, `
		INSERT INTO plans (code, name, plan_type, price, traffic_bytes, duration_days, upload_limit_kbps, download_limit_kbps, max_devices, max_ips, is_active)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, TRUE)
		RETURNING id, is_active
	`, p.Code, p.Name, p.PlanType, p.Price, p.TrafficBytes, p.DurationDays, p.UploadLimit, p.DownloadLimit, p.MaxDevices, p.MaxIPs).Scan(&p.ID, &p.IsActive)
	return p, err
}

func (s *Service) ListPlans(ctx context.Context) ([]Plan, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, code, name, plan_type, price, traffic_bytes, duration_days, upload_limit_kbps, download_limit_kbps, max_devices, max_ips, is_active
		FROM plans WHERE is_active = TRUE ORDER BY price ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var plans []Plan
	for rows.Next() {
		var p Plan
		if err := rows.Scan(&p.ID, &p.Code, &p.Name, &p.PlanType, &p.Price, &p.TrafficBytes, &p.DurationDays, &p.UploadLimit, &p.DownloadLimit, &p.MaxDevices, &p.MaxIPs, &p.IsActive); err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, rows.Err()
}

// ایجاد نماینده و ثبت رابطه در جدول درختی reseller_tree
func (s *Service) CreateReseller(ctx context.Context, r Reseller) (Reseller, error) {
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return r, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	levelDepth := 1
	if r.ParentResellerID != nil {
		var parentDepth int
		var allowSub bool
		var maxSubDepth int
		err := tx.QueryRow(ctx, `
			SELECT level_depth, allow_sub_resellers, max_sub_depth
			FROM resellers WHERE id = $1
		`, *r.ParentResellerID).Scan(&parentDepth, &allowSub, &maxSubDepth)
		if err != nil {
			return r, errors.New("parent reseller not found")
		}
		if !allowSub {
			return r, errors.New("parent reseller is not allowed to create sub-resellers")
		}
		levelDepth = parentDepth + 1
		if maxSubDepth > 0 && levelDepth > maxSubDepth {
			return r, errors.New("max sub-reseller depth exceeded")
		}
	}

	r.LevelDepth = levelDepth
	if r.Status == "" {
		r.Status = "active"
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO resellers (admin_id, parent_reseller_id, level_depth, credit_limit, allow_sub_resellers, max_sub_depth, max_customers, commission_percent, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id
	`, r.AdminID, r.ParentResellerID, r.LevelDepth, r.CreditLimit, r.AllowSubResellers, r.MaxSubDepth, r.MaxCustomers, r.CommissionPct, r.Status).Scan(&r.ID)
	if err != nil {
		return r, err
	}

	// ثبت خودِ نماینده با فاصله صفر در درخت
	if _, err := tx.Exec(ctx, `
		INSERT INTO reseller_tree (ancestor_id, descendant_id, depth) VALUES ($1, $1, 0)
	`, r.ID); err != nil {
		return r, err
	}

	// ثبت اجداد نماینده در صورت وجود والد
	if r.ParentResellerID != nil {
		if _, err := tx.Exec(ctx, `
			INSERT INTO reseller_tree (ancestor_id, descendant_id, depth)
			SELECT ancestor_id, $1, depth + 1
			FROM reseller_tree
			WHERE descendant_id = $2
		`, r.ID, *r.ParentResellerID); err != nil {
			return r, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return r, err
	}
	return r, nil
}