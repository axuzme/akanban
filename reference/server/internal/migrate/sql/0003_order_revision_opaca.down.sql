-- Reverte 0003: volta o tipo inteiro do feed (revisões opacas não têm equivalente numérico: viram 0).
-- O contador por coluna não é restaurado (o valor opaco é recalculado na leitura pelo código antigo = 0).
ALTER TABLE reorders ALTER COLUMN order_revision TYPE integer USING 0;
