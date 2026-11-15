-- akanban 0.1.0 (ADENDO 3 C2): order_revision é string OPACA (hash dos ids vivos, calculado na leitura).
-- O contador por coluna deixa de existir; o feed op:"reorder" guarda a revisão como texto.
ALTER TABLE reorders ALTER COLUMN order_revision TYPE text USING order_revision::text;
UPDATE resources SET data = data - 'order_revision' WHERE kind = 'column' AND data ? 'order_revision';
