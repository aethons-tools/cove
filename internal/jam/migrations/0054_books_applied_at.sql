-- When a request on the block model landed (COV-1106): ApplyTree sets
-- applied_at, and a page's history lists the applied requests that touched
-- it, newest first. A request applied before this release takes the time its
-- unit last moved to done, which lands it; one with no such move keeps NULL.
ALTER TABLE book_tree_requests ADD COLUMN applied_at timestamptz;

UPDATE book_tree_requests q SET applied_at = (
    SELECT max(e.at) FROM unit_events e
    WHERE e.unit_id = q.unit_id AND e.kind = 'status.moved' AND e.data->>'status' = 'done')
WHERE q.state = 'applied' AND q.unit_id <> '';
