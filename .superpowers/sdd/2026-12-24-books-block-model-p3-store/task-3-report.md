# Task 3 report: Mem as a TreeStore
BASE 8533f41; HEAD 6394867. Files: internal/books/mem_tree.go (new), mem.go, mem_test.go (TestMemTree), tree_store.go (MaxNextIDs = 10000), bookstest/tree.go (suite fix).
- Tests: go test ./internal/books/... passes (TestMem, TestMemTree); go build ./... ok. -race unavailable (no cgo).
- Marks refusals: one helper memProject.refuseTree (nil-safe), used by Replace, ReplaceChecked, CreateRequest, Convert, SetCopyCursor, SetCheck and Mem.request (which covers UpdateRequest, SetRequestState, Apply, Remove). SetMap untouched.
- Suite fix: 'switch' subtest's SetMap used MapYAML with "Cove" renamed, but the fixture map links to a missing district so ParseValidMap refused it; now uses "title: Other\ndistricts: []\n" at the map's current version.
- Deviations: memTree has no `states` field; a request's Check lives on the stored request, findings in memTree.findings (R5). ApplyTree validates only written pages/files plus path collisions with untouched pages (nav not checked, since a landing may remove a page the nav names, as the suite does).
- Docs step skipped (controller's).
