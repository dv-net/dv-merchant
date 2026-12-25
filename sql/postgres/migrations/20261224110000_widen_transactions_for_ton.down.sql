-- bc_uniq_key stays wide: the keys of TON events do not fit in the previous length
ALTER TABLE transactions
    ALTER COLUMN fee TYPE numeric(28, 8);
