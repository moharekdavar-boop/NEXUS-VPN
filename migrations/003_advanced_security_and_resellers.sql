CREATE TABLE IF NOT EXISTS reseller_commissions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    reseller_id UUID NOT NULL REFERENCES resellers(id) ON DELETE CASCADE,
    source_invoice_id UUID REFERENCES invoices(id) ON DELETE SET NULL,
    level_diff INT NOT NULL DEFAULT 1,
    commission_amount NUMERIC(18, 4) NOT NULL,
    currency VARCHAR(16) NOT NULL DEFAULT 'IRR',
    status VARCHAR(20) NOT NULL DEFAULT 'settled',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS api_tokens (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id UUID NOT NULL,
    name VARCHAR(120) NOT NULL,
    token_prefix VARCHAR(16) NOT NULL,
    token_hash TEXT NOT NULL,
    scopes TEXT[] NOT NULL DEFAULT ARRAY['read']::TEXT[],
    revoked BOOLEAN NOT NULL DEFAULT FALSE,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS dns_profiles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR(120) UNIQUE NOT NULL,
    servers JSONB NOT NULL DEFAULT '[]'::jsonb,
    rules JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_default BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS routing_rules (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR(120) NOT NULL,
    priority INT NOT NULL DEFAULT 100,
    domain_list TEXT[] NOT NULL DEFAULT '{}'::TEXT[],
    ip_list TEXT[] NOT NULL DEFAULT '{}'::TEXT[],
    outbound_tag VARCHAR(64) NOT NULL DEFAULT 'direct',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS firewall_rules (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id UUID REFERENCES nodes(id) ON DELETE CASCADE,
    action VARCHAR(16) NOT NULL CHECK (action IN ('allow', 'drop', 'reject')),
    protocol VARCHAR(16) NOT NULL DEFAULT 'tcp',
    port_spec VARCHAR(64) NOT NULL,
    source_cidr VARCHAR(64) NOT NULL DEFAULT '0.0.0.0/0',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS certificates (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    domain VARCHAR(255) NOT NULL,
    cert_type VARCHAR(32) NOT NULL DEFAULT 'tls', -- tls, mtls_ca, wireguard, openvpn
    cert_pem_enc TEXT NOT NULL,
    key_pem_enc TEXT NOT NULL,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE subscriptions
    ADD COLUMN IF NOT EXISTS reset_period VARCHAR(20) NOT NULL DEFAULT 'none', -- none, daily, weekly, monthly
    ADD COLUMN IF NOT EXISTS allowed_hours VARCHAR(32) NOT NULL DEFAULT '00:00-23:59',
    ADD COLUMN IF NOT EXISTS max_ips INT NOT NULL DEFAULT 2,
    ADD COLUMN IF NOT EXISTS concurrent_limit INT NOT NULL DEFAULT 2;