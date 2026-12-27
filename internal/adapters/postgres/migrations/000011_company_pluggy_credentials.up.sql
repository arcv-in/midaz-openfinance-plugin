-- Pluggy application of a company, used in place of the one in PLUGGY_CLIENT_ID. The secret is encrypted.
CREATE TABLE IF NOT EXISTS pluggy_credentials (
    company_id UUID PRIMARY KEY,
    client_id VARCHAR(100) NOT NULL,
    client_secret BYTEA NOT NULL,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

-- Application the bank was connected with, the only one that can read it. NULL is the one in PLUGGY_CLIENT_ID.
ALTER TABLE bank_connections ADD COLUMN IF NOT EXISTS pluggy_client_id VARCHAR(100);
