CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- ۱. نقش‌ها و دسترسی‌ها
CREATE TABLE roles (
    id SERIAL PRIMARY KEY,
    code VARCHAR(50) UNIQUE NOT NULL, -- super_admin, admin, main_reseller, reseller, seller, customer
    name VARCHAR(100) NOT NULL,
    is_system BOOLEAN NOT NULL DEFAULT TRUE
);

CREATE TABLE admins (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username VARCHAR(100) UNIQUE NOT NULL,
    email VARCHAR(150) UNIQUE,
    password_hash TEXT NOT NULL,
    totp_secret_enc TEXT,
    totp_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    role_id INT NOT NULL REFERENCES roles(id),
    status VARCHAR(20) NOT NULL DEFAULT 'active', -- active, suspended
    last_login_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ۲. گروه‌های کاربری و کاربران نهایی
CREATE TABLE user_groups (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR(100) UNIQUE NOT NULL,
    description TEXT,
    default_speed_limit_kbps BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username VARCHAR(100) UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'active', -- active, suspended, expired, depleted
    created_by_admin_id UUID REFERENCES admins(id),
    reseller_id UUID,
    user_group_id UUID REFERENCES user_groups(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ۳. نمایندگی تک‌سطحی و چندسطحی
CREATE TABLE resellers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_id UUID UNIQUE NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
    parent_reseller_id UUID REFERENCES resellers(id),
    level_depth INT NOT NULL DEFAULT 1,
    credit_limit NUMERIC(18, 4) NOT NULL DEFAULT 0,
    allow_sub_resellers BOOLEAN NOT NULL DEFAULT FALSE,
    max_sub_depth INT NOT NULL DEFAULT 0,
    max_customers INT NOT NULL DEFAULT 0,
    commission_percent NUMERIC(5, 2) NOT NULL DEFAULT 0,
    status VARCHAR(20) NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE reseller_tree (
    ancestor_id UUID NOT NULL REFERENCES resellers(id) ON DELETE CASCADE,
    descendant_id UUID NOT NULL REFERENCES resellers(id) ON DELETE CASCADE,
    depth INT NOT NULL,
    PRIMARY KEY (ancestor_id, descendant_id)
);

-- ۴. کیف پول و دفترکل تغییرناپذیر مالی
CREATE TABLE wallets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_type VARCHAR(20) NOT NULL, -- admin, user
    owner_id UUID NOT NULL,
    currency VARCHAR(10) NOT NULL DEFAULT 'IRR',
    cached_balance NUMERIC(18, 4) NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (owner_type, owner_id, currency)
);

CREATE TABLE transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tracking_code VARCHAR(64) UNIQUE NOT NULL,
    idempotency_key VARCHAR(128) UNIQUE NOT NULL,
    initiator_id UUID,
    status VARCHAR(20) NOT NULL DEFAULT 'completed', -- pending, completed, failed, reversed
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE wallet_entries (
    id BIGSERIAL PRIMARY KEY,
    wallet_id UUID NOT NULL REFERENCES wallets(id),
    transaction_id UUID NOT NULL REFERENCES transactions(id),
    entry_type VARCHAR(10) NOT NULL CHECK (entry_type IN ('credit', 'debit')),
    amount NUMERIC(18, 4) NOT NULL CHECK (amount > 0),
    balance_before NUMERIC(18, 4) NOT NULL,
    balance_after NUMERIC(18, 4) NOT NULL,
    reference_type VARCHAR(50),
    reference_id VARCHAR(100),
    description TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ۵. پلن‌ها و اشتراک‌ها
CREATE TABLE plans (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code VARCHAR(64) UNIQUE NOT NULL,
    name VARCHAR(120) NOT NULL,
    plan_type VARCHAR(30) NOT NULL DEFAULT 'public', -- public, private, reseller, group, trial, renewal, promo, shared
    price NUMERIC(18, 4) NOT NULL DEFAULT 0,
    traffic_bytes BIGINT, -- NULL = نامحدود
    duration_days INT NOT NULL DEFAULT 30,
    upload_limit_kbps BIGINT NOT NULL DEFAULT 0,
    download_limit_kbps BIGINT NOT NULL DEFAULT 0,
    max_devices INT NOT NULL DEFAULT 2,
    max_ips INT NOT NULL DEFAULT 2,
    allowed_engines TEXT[] NOT NULL DEFAULT ARRAY['xray','singbox','wireguard','openvpn','ipsec'],
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE subscriptions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plan_id UUID REFERENCES plans(id),
    sub_token VARCHAR(128) UNIQUE NOT NULL,
    client_uuid UUID NOT NULL DEFAULT gen_random_uuid(),
    client_password VARCHAR(128) NOT NULL,
    start_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL,
    traffic_limit_bytes BIGINT, -- NULL = نامحدود
    traffic_used_bytes BIGINT NOT NULL DEFAULT 0,
    upload_used_bytes BIGINT NOT NULL DEFAULT 0,
    download_used_bytes BIGINT NOT NULL DEFAULT 0,
    speed_limit_kbps BIGINT NOT NULL DEFAULT 0,
    max_devices INT NOT NULL DEFAULT 2,
    auto_renew BOOLEAN NOT NULL DEFAULT FALSE,
    status VARCHAR(20) NOT NULL DEFAULT 'active', -- active, expired, depleted, suspended
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ۶. سرورها، Agentها و لاگ حسابرسی
CREATE TABLE nodes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR(120) NOT NULL,
    host VARCHAR(255) NOT NULL,
    agent_url VARCHAR(255) NOT NULL,
    region VARCHAR(64),
    status VARCHAR(20) NOT NULL DEFAULT 'online', -- online, offline, maintenance
    config_revision BIGINT NOT NULL DEFAULT 1,
    last_heartbeat_at TIMESTAMPTZ,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE audit_logs (
    id BIGSERIAL PRIMARY KEY,
    actor_type VARCHAR(30) NOT NULL,
    actor_id VARCHAR(100),
    action VARCHAR(100) NOT NULL,
    target_type VARCHAR(50),
    target_id VARCHAR(100),
    ip_address VARCHAR(64),
    details JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO roles (code, name) VALUES
    ('super_admin', 'Super Admin'),
    ('admin', 'Admin'),
    ('main_reseller', 'Main Reseller'),
    ('reseller', 'Reseller'),
    ('seller', 'Seller'),
    ('customer', 'Customer')
ON CONFLICT (code) DO NOTHING;