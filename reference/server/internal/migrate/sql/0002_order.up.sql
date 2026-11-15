-- akanban 0.1.0 (ordem): feed op:"reorder", escopo de cards (board, coluna) e índice de polling.

-- Itens de feed op:"reorder" (só modo rank_stability=derived): seq próprio no workspace, mesma fonte do akanbanseq.
CREATE TABLE reorders (
    tenant_id      text NOT NULL,
    workspace_id   text NOT NULL,
    seq            bigint NOT NULL,
    board_id       text NOT NULL,
    column_id      text COLLATE "C" NOT NULL,
    ordered_ids    jsonb NOT NULL,
    order_revision integer NOT NULL,
    origin         text,
    at             timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, workspace_id, seq)
);

-- Escopo da ordem de cards = (board, coluna); listagens por pai são VISTAS (spec/04 §4.14).
UPDATE resources SET scope = 'card:' || board_id || ':' || column_id WHERE kind = 'card';

-- Polling: updated_since estrito ordenado por (updated_at, id).
CREATE INDEX resources_updated ON resources (tenant_id, kind, board_id, updated_at, id);
