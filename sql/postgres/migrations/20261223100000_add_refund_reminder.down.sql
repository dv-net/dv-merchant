DELETE FROM settings WHERE name = 'aml_refund_email_notification';

DELETE FROM notifications WHERE type = 'aml_refund';

DROP INDEX IF EXISTS blocked_transactions_next_refund_reminder_at_idx;

ALTER TABLE blocked_transactions
    DROP COLUMN IF EXISTS next_refund_reminder_at;
