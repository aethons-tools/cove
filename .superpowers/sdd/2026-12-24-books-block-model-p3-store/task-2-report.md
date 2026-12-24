# Task 2 report
BASE 9e8ad8846193785552f20036ce6bae764de794bc, HEAD 8533f4166675a94a75603931924a6ba7f4e9ec05.
Created internal/books/bookstest/tree.go: Stores, RunTree, TreeFixture (all subtests in the brief, plus "apply a standing request"). go vet ./internal/books/bookstest and go vet -tags integration ./internal/jam/... pass. Suite not run (no store yet; Tasks 3/4).
Choices: R20 followed (third landing creates and approves COV-3); R5 (fixture findings carry their request id; COV-1 also has a Check); standing test moves COV-1 to Building then applies again; pagesAt compares by id order; view test PutBooks from a goroutine inside ViewTree and waits (Mem/Pg views don't block writers).
Docs step skipped (controller's), per ledger.
