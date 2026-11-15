DROP INDEX IF EXISTS resources_updated;
UPDATE resources SET scope = 'card:' || board_id || ':' || column_id || ':' || COALESCE(parent_id, '') WHERE kind = 'card';
DROP TABLE IF EXISTS reorders;
