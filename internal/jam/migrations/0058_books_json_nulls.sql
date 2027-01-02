-- The books tables' other list columns hold JSON arrays from this migration
-- on too (0052 did nav, after and edits): book_tree_pages.front and
-- book_sets.tree_findings. Jam wrote a page with no front matter, and a check
-- with no findings, as JSON null (Go's nil slice); it writes [] now, and this
-- sets the rows it wrote before to [] (COV-1128). The store reads either as
-- empty.
UPDATE book_tree_pages SET front = '[]' WHERE jsonb_typeof(front) = 'null';
UPDATE book_sets SET tree_findings = '[]' WHERE jsonb_typeof(tree_findings) = 'null';
