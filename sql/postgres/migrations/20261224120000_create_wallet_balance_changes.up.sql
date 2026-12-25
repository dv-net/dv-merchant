-- Changes of the native balance of hot wallets besides deposits and their fees: sent, attached and
-- returned amounts, fees of sending. Used by blockchains where transfers do not tell what the sender has spent (TON).
CREATE TABLE IF NOT EXISTS wallet_balance_changes
(
    id                 uuid      DEFAULT gen_random_uuid() NOT NULL PRIMARY KEY,
    blockchain         varchar(255)                        NOT NULL,
    currency_id        varchar(255)                        NOT NULL REFERENCES currencies,
    address            varchar(255)                        NOT NULL,
    tx_hash            varchar(255)                        NOT NULL,
    -- signed, the fee must not be subtracted from it
    amount             numeric(90, 50)                     NOT NULL,
    fee                numeric(90, 50)                     NOT NULL,
    network_created_at timestamp                           NOT NULL,
    created_at         timestamp DEFAULT now()             NOT NULL,
    UNIQUE (address, tx_hash, blockchain)
);
