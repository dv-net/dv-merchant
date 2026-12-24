-- name: GetAllWithTxByWalletID :many
SELECT bt.*,
       t.tx_hash,
       t.amount,
       t.amount_usd,
       t.currency_id,
       c.code AS currency_code,
       t.blockchain,
       t.from_address,
       t.to_address
FROM blocked_transactions bt
         INNER JOIN transactions t ON t.id = bt.transaction_id
         INNER JOIN currencies c ON c.id = t.currency_id
WHERE bt.wallet_id = $1
ORDER BY bt.created_at DESC;

-- name: GetUnclaimedByWalletID :many
SELECT bt.*,
       t.tx_hash,
       t.amount,
       t.amount_usd,
       t.currency_id,
       c.code AS currency_code,
       t.blockchain,
       t.from_address,
       t.to_address
FROM blocked_transactions bt
         INNER JOIN transactions t ON t.id = bt.transaction_id
         INNER JOIN currencies c ON c.id = t.currency_id
WHERE bt.wallet_id = $1
  AND NOT EXISTS (
    SELECT 1
    FROM refund_requests rr
    WHERE rr.blocked_transaction_id = bt.id
  )
ORDER BY bt.created_at DESC;

-- name: GetBlockReasonsByTransactionID :one
SELECT block_reasons
FROM blocked_transactions
WHERE transaction_id = $1;

-- name: GetByTransactionID :one
SELECT *
FROM blocked_transactions
WHERE transaction_id = $1;


-- name: ClaimRefundReminders :many
-- Takes the blocked transactions whose reminder is due and moves them to the next daily slot. Slots are
-- counted from created_at: the time does not drift and slots missed during a downtime are skipped.
-- Reminders stop (null) when a refund is requested or the storage period ends; such rows
-- are returned with should_send = false.
WITH due AS (
    SELECT b.id,
           floor(extract(epoch FROM now()::timestamp - b.created_at) / 86400)::int AS days_passed,
           EXISTS (SELECT 1 FROM refund_requests rr WHERE rr.blocked_transaction_id = b.id) AS refund_requested
    FROM blocked_transactions b
    WHERE b.next_refund_reminder_at <= now()
    ORDER BY b.next_refund_reminder_at
    LIMIT sqlc.arg(max_items)::int
    FOR UPDATE OF b SKIP LOCKED
)
UPDATE blocked_transactions bt
SET next_refund_reminder_at = CASE
        WHEN due.refund_requested OR due.days_passed + 1 >= sqlc.arg(storage_days)::int THEN NULL
        ELSE bt.created_at + interval '1 day' * (due.days_passed + 1)
    END
FROM due,
     transactions t,
     currencies c,
     wallets w
WHERE bt.id = due.id
  AND t.id = bt.transaction_id
  AND c.id = t.currency_id
  AND w.id = bt.wallet_id
RETURNING bt.id,
    bt.store_id,
    bt.wallet_id,
    bt.risk_level,
    bt.block_reasons,
    t.tx_hash,
    t.amount_usd,
    t.created_at AS payment_date,
    c.code AS currency_code,
    t.blockchain,
    w.email,
    w.locale,
    (sqlc.arg(storage_days)::int - due.days_passed)::int AS days_left,
    (NOT due.refund_requested AND due.days_passed < sqlc.arg(storage_days)::int)::boolean AS should_send;
