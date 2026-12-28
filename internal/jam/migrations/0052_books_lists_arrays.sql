-- The books tables' list columns hold JSON arrays from this migration on:
-- book_tree_books.nav and book_tree_requests.after and edits. Jam wrote an
-- empty list as JSON null (Go's nil slice), which jsonb_array_elements
-- refuses (0048 reads either; COV-1096); it writes [] now, and this sets the
-- rows it wrote before to [].
UPDATE book_tree_books SET nav = '[]' WHERE jsonb_typeof(nav) <> 'array';
UPDATE book_tree_requests SET after = '[]' WHERE jsonb_typeof(after) <> 'array';
UPDATE book_tree_requests SET edits = '[]' WHERE jsonb_typeof(edits) <> 'array';
