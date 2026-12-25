-- The key of a TON event is the hash of a message and the kind of the asset: 71 characters.
-- GRAM has 9 decimals, the fee was rounded to 8.
-- Neither change rewrites the tables: a longer varchar and a numeric without limits are only
-- updates of the catalog.
ALTER TABLE transactions
    ALTER COLUMN bc_uniq_key TYPE varchar(255),
    ALTER COLUMN fee TYPE numeric;

ALTER TABLE unconfirmed_transactions
    ALTER COLUMN bc_uniq_key TYPE varchar(255);
