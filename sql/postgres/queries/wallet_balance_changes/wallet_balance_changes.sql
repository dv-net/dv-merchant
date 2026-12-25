-- name: Create :execrows
-- a change is reported again after a restart of the scanner
INSERT INTO wallet_balance_changes (blockchain, currency_id, address, tx_hash, amount, fee, network_created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (address, tx_hash, blockchain) DO NOTHING;
