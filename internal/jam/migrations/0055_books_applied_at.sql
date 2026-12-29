-- When a request on the block model landed (COV-1106): ApplyTree sets
-- applied_at, and a page's history lists the applied requests that touched
-- it, newest first. (0055, not 0054: #1265 takes 0054.)
--
-- A request applied before this release takes the time its unit first
-- became done, which landed it: a spec lands on its unit's first move to
-- done, and ApplyTree refuses it after. Every event that can set the status
-- counts (ApplyUnitEvent): status.moved, a report done (unit.reported), a
-- tracker's observation (issue.observed, which carries the status only when
-- it changed), and unit.created and unit.cutover. One whose unit never
-- became done, or that is on no unit, keeps NULL.
ALTER TABLE book_tree_requests ADD COLUMN applied_at timestamptz;

UPDATE book_tree_requests q SET applied_at = (
    SELECT min(e.at) FROM unit_events e
    WHERE e.unit_id = q.unit_id AND CASE e.kind
        WHEN 'unit.reported' THEN e.data->>'state'
        WHEN 'status.moved' THEN e.data->>'status'
        WHEN 'issue.observed' THEN e.data->>'status'
        WHEN 'unit.created' THEN e.data->>'status'
        WHEN 'unit.cutover' THEN e.data->>'status'
    END = 'done')
WHERE q.state = 'applied' AND q.unit_id <> '';
