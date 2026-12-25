-- The payer of a blocked deposit is reminded about the refund once a day at the time of the block,
-- null when no more reminders are needed. The default is evaluated in the inserting transaction,
-- so it equals created_at + 1 day.
ALTER TABLE blocked_transactions
    ADD COLUMN next_refund_reminder_at timestamp;

-- existing deposits get the next reminder slot in the future, so there is no burst of emails after the update
UPDATE blocked_transactions bt
SET next_refund_reminder_at = bt.created_at + interval '1 day' *
    (floor(extract(epoch FROM now()::timestamp - bt.created_at) / 86400) + 1)
WHERE NOT EXISTS (SELECT 1 FROM refund_requests rr WHERE rr.blocked_transaction_id = bt.id);

ALTER TABLE blocked_transactions
    ALTER COLUMN next_refund_reminder_at SET DEFAULT now() + interval '1 day';

CREATE INDEX blocked_transactions_next_refund_reminder_at_idx
    ON blocked_transactions (next_refund_reminder_at)
    WHERE next_refund_reminder_at IS NOT NULL;

INSERT INTO notifications (category, type)
VALUES (null, 'aml_refund')
ON CONFLICT DO NOTHING;

INSERT INTO
	settings (model_id, model_type, name, value, created_at, is_mutable)
SELECT
	id,
	'Store',
	'aml_refund_email_notification',
	'enabled',
	NOW (),
	true
FROM
	stores ON CONFLICT DO NOTHING;
