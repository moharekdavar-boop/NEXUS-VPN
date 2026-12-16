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
	"golang.org/x/crypto/argon2"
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
	ID                uuid.UUID  `json:"id"`
	AdminID           uuid.UUID  `json:"admin_id"`
	ParentResellerID  *uuid.UUID `json:"parent_reseller_id,omitempty"`
	LevelDepth        int        `json:"level_depth"`
	CreditLimit       float64    `json:"credit_limit"`
	AllowSubResellers bool       `json:"allow_sub_resellers"`
	MaxSubDepth       int        `json:"max_sub_depth"`
	MaxCustomers      int        `json:"max_customers"`
	CommissionPct     float64    `json:"commission_percent"`
	Status            string     `json:"status"`
}

type PurchaseResult struct {
	InvoiceNumber  string    `json:"invoice_number"`
	UserID         uuid.UUID `json:"user_id"`
	SubscriptionID uuid.UUID `json:"subscription_id"`
	SubToken       string    `json:"sub_token"`
	ClientUUID     uuid.UUID `json:"client_uuid"`
	Subtotal       float64   `json:"subtotal"`
	DiscountAmount float64   `json:"discount_amount"`
	FinalAmount    float64   `json:"final_amount"`
	NewBalance     float64   `json:"new_balance"`
	ExpiresAt      time.Time `json:"expires_at"`
}

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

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

	if _, err := tx.Exec(ctx, `
		INSERT INTO reseller_tree (ancestor_id, descendant_id, depth) VALUES ($1, $1, 0)
	`, r.ID); err != nil {
		return r, err
	}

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

// خرید پلن با کیف پول، اعمال کد تخفیف، ثبت فاکتور و ایجاد اشتراک به صورت اتمیک
func (s *Service) PurchasePlanWithWallet(ctx context.Context, buyerID uuid.UUID, planID uuid.UUID, username, password, discountCode, idempotencyKey string) (PurchaseResult, error) {
	var res PurchaseResult
	if strings.TrimSpace(username) == "" || len(password) < 4 || idempotencyKey == "" {
		return res, errors.New("username, password, and idempotency_key are required")
	}

	var plan Plan
	err := s.db.QueryRow(ctx, `
		SELECT id, code, name, price, traffic_bytes, duration_days, download_limit_kbps, max_devices
		FROM plans WHERE id = $1 AND is_active = TRUE
	`, planID).Scan(&plan.ID, &plan.Code, &plan.Name, &plan.Price, &plan.TrafficBytes, &plan.DurationDays, &plan.DownloadLimit, &plan.MaxDevices)
	if err != nil {
		return res, errors.New("plan not found or inactive")
	}

	subtotal := plan.Price
	var discountAmount float64
	if strings.TrimSpace(discountCode) != "" {
		var dType string
		var dVal float64
		var maxUses, usedCount int
		var exp *time.Time
		err := s.db.QueryRow(ctx, `
			SELECT discount_type, discount_value, max_uses, used_count, expires_at
			FROM discount_codes WHERE code = $1 AND is_active = TRUE
		`, strings.ToUpper(strings.TrimSpace(discountCode))).Scan(&dType, &dVal, &maxUses, &usedCount, &exp)
		if err != nil {
			return res, errors.New("invalid discount code")
		}
		if exp != nil && time.Now().After(*exp) {
			return res, errors.New("discount code expired")
		}
		if maxUses > 0 && usedCount >= maxUses {
			return res, errors.New("discount code usage limit reached")
		}
		if dType == "percent" {
			discountAmount = subtotal * (dVal / 100.0)
		} else {
			discountAmount = dVal
		}
		if discountAmount > subtotal {
			discountAmount = subtotal
		}
	}

	finalAmount := subtotal - discountAmount
	if finalAmount < 0 {
		finalAmount = 0
	}

	walletID, err := s.EnsureWallet(ctx, "admin", buyerID, "IRR")
	if err != nil {
		return res, err
	}

	newBal, err := s.GetBalance(ctx, "admin", buyerID, "IRR")
	if err != nil {
		return res, err
	}
	if finalAmount > 0 {
		newBal, err = s.ApplyWalletEntry(ctx, walletID, "debit", finalAmount, idempotencyKey, "plan_purchase", plan.ID.String(), "Purchase plan "+plan.Code)
		if err != nil {
			return res, err
		}
	}

	salt := make([]byte, 16)
	pwHashBytes := argon2.IDKey([]byte(password), salt, 2, 64*1024, 4, 32)
	pwHash := fmt.Sprintf("%x:%x", salt, pwHashBytes)

	userID := uuid.New()
	subID := uuid.New()
	clientUUID := uuid.New()
	subToken := uuid.New().String() + uuid.New().String()[:12]
	expiresAt := time.Now().AddDate(0, 0, plan.DurationDays)
	invNum := fmt.Sprintf("INV-%d-%s", time.Now().Unix(), subID.String()[:6])

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO users (id, username, password_hash, status, created_by_admin_id)
		VALUES ($1, $2, $3, 'active', $4)
	`, userID, username, pwHash, buyerID); err != nil {
		return res, errors.New("username already exists")
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO subscriptions (id, user_id, plan_id, sub_token, client_uuid, client_password, expires_at, traffic_limit_bytes, speed_limit_kbps, max_devices, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'active')
	`, subID, userID, plan.ID, subToken, clientUUID, password, expiresAt, plan.TrafficBytes, plan.DownloadLimit, plan.MaxDevices); err != nil {
		return res, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO invoices (invoice_number, buyer_type, buyer_id, plan_id, discount_code, subtotal, discount_amount, total_amount, status)
		VALUES ($1, 'admin', $2, $3, NULLIF($4, ''), $5, $6, $7, 'paid')
	`, invNum, buyerID, plan.ID, strings.ToUpper(strings.TrimSpace(discountCode)), subtotal, discountAmount, finalAmount); err != nil {
		return res, err
	}

	if strings.TrimSpace(discountCode) != "" {
		_, _ = tx.Exec(ctx, `
			UPDATE discount_codes SET used_count = used_count + 1 WHERE code = $1
		`, strings.ToUpper(strings.TrimSpace(discountCode)))
	}

	if err := tx.Commit(ctx); err != nil {
		return res, err
	}

	return PurchaseResult{
		InvoiceNumber:  invNum,
		UserID:         userID,
		SubscriptionID: subID,
		SubToken:       subToken,
		ClientUUID:     clientUUID,
		Subtotal:       subtotal,
		DiscountAmount: discountAmount,
		FinalAmount:    finalAmount,
		NewBalance:     newBal,
		ExpiresAt:      expiresAt,
	}, nil
}

// ثبت Callback درگاه پرداخت آنلاین و شارژ خودکار کیف پول با جلوگیری از تکرار
func (s *Service) ProcessPaymentCallback(ctx context.Context, gatewayCode, externalRef string, ownerType string, ownerID uuid.UUID, amount float64) (float64, error) {
	if amount <= 0 || externalRef == "" {
		return 0, errors.New("invalid callback amount or external_ref")
	}
	var exists string
	if err := s.db.QueryRow(ctx, `SELECT external_ref FROM payment_callbacks WHERE external_ref = $1`, externalRef).Scan(&exists); err == nil {
		return s.GetBalance(ctx, ownerType, ownerID, "IRR")
	}

	walletID, err := s.EnsureWallet(ctx, ownerType, ownerID, "IRR")
	if err != nil {
		return 0, err
	}
	newBal, err := s.ApplyWalletEntry(ctx, walletID, "credit", amount, "cb-"+externalRef, "gateway_callback", externalRef, "Gateway topup "+gatewayCode)
	if err != nil {
		return 0, err
	}
	_, _ = s.db.Exec(ctx, `
		INSERT INTO payment_callbacks (gateway_code, external_ref, wallet_id, amount, status)
		VALUES ($1, $2, $3, $4, 'verified') ON CONFLICT (external_ref) DO NOTHING
	`, gatewayCode, externalRef, walletID, amount)
	return newBal, nil
}