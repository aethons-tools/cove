package intercom

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// Log is an in-memory channel log, for tests and tooling (serve's is
// intercompg). It continues an optional legacy log, as the Postgres log
// continues its legacy tables.
type Log struct {
	mu         sync.Mutex
	legacy     LegacyStore
	cutover    int64
	nextSeq    int64
	msgs       []Squawk
	deliveries map[int64][]ident.ID // seq → audience
	asks       map[string]Ask       // the asks read-model, by ask id
	blobs      map[ident.ID]Blob    // attachment metadata
	boards     map[ident.ID]Board
	elements   map[ident.ID]map[string]Element // board → element id → element
	// shortLast is each kind's last short id number, shortNum each blob's
	// and board's number, and shortID each kind's numbers' blobs and boards.
	shortLast map[ident.Kind]uint64
	shortNum  map[ident.ID]uint64
	shortID   map[ident.Kind]map[uint64]ident.ID
}

// NewMemLog returns an empty channel log continuing legacy (nil: none).
func NewMemLog(legacy LegacyStore) *Log {
	l := &Log{legacy: legacy, cutover: 1, deliveries: map[int64][]ident.ID{}, asks: map[string]Ask{}, blobs: map[ident.ID]Blob{}, boards: map[ident.ID]Board{}, elements: map[ident.ID]map[string]Element{},
		shortLast: map[ident.Kind]uint64{}, shortNum: map[ident.ID]uint64{}, shortID: map[ident.Kind]map[uint64]ident.ID{}}
	if legacy != nil {
		if tail, ok := legacy.TailSeq(); ok {
			l.cutover = tail + 1
		}
	}
	l.nextSeq = l.cutover
	return l
}

var _ Store = (*Log)(nil)

func (l *Log) Close() error { return nil }

func (l *Log) CutoverSeq() int64 { return l.cutover }

func (l *Log) Append(m Squawk, audience []ident.ID) (Squawk, error) {
	m, err := Prepare(m)
	if err != nil {
		return Squawk{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.seqOf(m.ID); ok {
		return Squawk{}, fmt.Errorf("%w: %q", ErrDuplicateID, m.ID)
	}
	m, ask, isAsk, err := FoldAsk(m, func(id string) (Ask, bool) { a, ok := l.asks[id]; return a, ok })
	if err != nil {
		return Squawk{}, err
	}
	m, bound, err := FoldBlobs(m, func(id ident.ID) (Blob, bool) { b, ok := l.blobs[id]; return b, ok })
	if err != nil {
		return Squawk{}, err
	}
	for _, b := range bound {
		l.blobs[b.ID] = b
	}
	m.Seq = l.nextSeq
	l.nextSeq++
	l.msgs = append(l.msgs, m)
	if isAsk {
		ask.LastSeq = m.Seq
		l.asks[ask.ID] = ask
	}
	aud := slices.Clone(audience)
	slices.Sort(aud)
	l.deliveries[m.Seq] = slices.Compact(aud)
	return m, nil
}

// since returns the squawks keep selects after a seq, ascending, the first
// limit (<= 0: all).
func (l *Log) since(keep func(Squawk) bool, afterSeq int64, limit int) []Squawk {
	out := l.matching(keep, func(seq int64) bool { return seq > afterSeq })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// before returns the limit squawks keep selects nearest below a seq (<= 0:
// the end), ascending.
func (l *Log) before(keep func(Squawk) bool, beforeSeq int64, limit int) []Squawk {
	out := l.matching(keep, func(seq int64) bool { return beforeSeq <= 0 || seq < beforeSeq })
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func (l *Log) matching(keep func(Squawk) bool, inRange func(int64) bool) []Squawk {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Squawk
	for _, m := range l.msgs {
		if inRange(m.Seq) && keep(m) {
			out = append(out, m)
		}
	}
	return out
}

func (l *Log) delivered(p ident.ID) func(Squawk) bool {
	return func(m Squawk) bool { return slices.Contains(l.deliveries[m.Seq], p) }
}

// involved selects the squawks p authored or was delivered.
func (l *Log) involved(p ident.ID) func(Squawk) bool {
	heard := l.delivered(p)
	return func(m Squawk) bool { return m.From == p || heard(m) }
}

func (l *Log) inChannel(ch ident.ID) func(Squawk) bool {
	return func(m Squawk) bool { return m.Channel == ch }
}

func (l *Log) InboxSince(p ident.ID, afterSeq int64, limit int) []Squawk {
	return l.since(l.delivered(p), afterSeq, limit)
}

func (l *Log) InboxBefore(p ident.ID, beforeSeq int64, limit int) []Squawk {
	return l.before(l.delivered(p), beforeSeq, limit)
}

func (l *Log) ActivitySince(p ident.ID, afterSeq int64, limit int) []Squawk {
	return l.since(l.involved(p), afterSeq, limit)
}

func (l *Log) ActivityBefore(p ident.ID, beforeSeq int64, limit int) []Squawk {
	return l.before(l.involved(p), beforeSeq, limit)
}

func (l *Log) ChannelSince(ch ident.ID, afterSeq int64, limit int) []Squawk {
	return l.since(l.inChannel(ch), afterSeq, limit)
}

func (l *Log) ChannelBefore(ch ident.ID, beforeSeq int64, limit int) []Squawk {
	return l.before(l.inChannel(ch), beforeSeq, limit)
}

// ChannelBeforeErr is ChannelBefore: a memory read never fails.
func (l *Log) ChannelBeforeErr(ch ident.ID, beforeSeq int64, limit int) ([]Squawk, error) {
	return l.ChannelBefore(ch, beforeSeq, limit), nil
}

func (l *Log) ListSince(afterSeq int64, limit int) []Squawk {
	return l.since(func(Squawk) bool { return true }, afterSeq, limit)
}

func (l *Log) ReadThread(rootID string) []Squawk {
	return l.since(func(m Squawk) bool { return m.ID == rootID || m.ReplyTo == rootID }, 0, 0)
}

func (l *Log) InboxChannels(p ident.ID) []ChannelStat {
	last := map[ident.ID]int64{}
	for _, m := range l.since(l.delivered(p), 0, 0) {
		last[m.Channel] = m.Seq
	}
	var out []ChannelStat
	for ch, seq := range last {
		out = append(out, ChannelStat{Channel: ch, LastSeq: seq})
	}
	slices.SortFunc(out, func(a, b ChannelStat) int { return strings.Compare(string(a.Channel), string(b.Channel)) })
	return out
}

func (l *Log) SeqOf(id string) (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seqOf(id)
}

// seqOf resolves id in either log. Caller holds mu.
func (l *Log) seqOf(id string) (int64, bool) {
	for _, m := range l.msgs {
		if m.ID == id {
			return m.Seq, true
		}
	}
	if l.legacy != nil {
		return l.legacy.SeqOf(id)
	}
	return 0, false
}

func (l *Log) SeenIDs(prefix string) []string {
	var out []string
	if l.legacy != nil {
		out = l.legacy.SeenIDs(prefix)
	}
	for _, m := range l.ListSince(0, 0) {
		if strings.HasPrefix(m.ID, prefix) {
			out = append(out, m.ID)
		}
	}
	return out
}

func (l *Log) TailSeq() (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.msgs); n > 0 {
		return l.msgs[n-1].Seq, true
	}
	if l.legacy != nil {
		return l.legacy.TailSeq()
	}
	return 0, false
}

func (l *Log) GetAsk(id string) (Ask, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.asks[id]
	return a, ok
}

func (l *Log) ListAsks(f AskFilter) []Ask {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Ask
	for _, a := range l.asks {
		if f.Match(a) {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b Ask) int { return int(a.LastSeq - b.LastSeq) })
	return out
}

func (l *Log) CreateBlob(b Blob) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.blobs[b.ID]; ok {
		return fmt.Errorf("intercom: blob %s exists", b.ID)
	}
	b.State = BlobPending
	l.blobs[b.ID] = b
	l.numberShort(b.ID)
	return nil
}

func (l *Log) GetBlob(id ident.ID) (Blob, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.blobs[id]
	return b, ok
}

func (l *Log) PendingBlobsBefore(t time.Time) []Blob {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Blob
	for _, b := range l.blobs {
		if b.State == BlobPending && b.Created.Before(t) {
			out = append(out, b)
		}
	}
	return out
}

func (l *Log) DeleteBlob(id ident.ID) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.blobs[id]; ok && b.State != BlobPending {
		return ErrBlobAttached
	}
	delete(l.blobs, id)
	delete(l.shortID[ident.Blob], l.shortNum[id])
	delete(l.shortNum, id)
	return nil
}

func (l *Log) CreateBoard(b Board) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.boards[b.ID]; ok {
		return fmt.Errorf("intercom: board %s exists", b.ID)
	}
	b.Seq = 0
	l.boards[b.ID] = b
	l.numberShort(b.ID)
	l.elements[b.ID] = map[string]Element{}
	return nil
}

func (l *Log) GetBoard(id ident.ID) (Board, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.boards[id]
	return b, ok
}

func (l *Log) ListBoards(channel ident.ID) []Board {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Board
	for _, b := range l.boards {
		if b.Channel == channel {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b Board) int {
		if c := a.Created.Compare(b.Created); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})
	return out
}

func (l *Log) MergeElements(board ident.ID, els []Element) (int64, []Element, error) {
	if err := checkBatch(els); err != nil {
		return 0, nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.boards[board]
	if !ok {
		return 0, nil, ErrNoBoard
	}
	stored := l.elements[board]
	next := b.Seq + 1
	accepted := false
	var lost []Element
	for _, e := range els {
		if cur, ok := stored[e.ID]; ok && !Wins(e, cur) {
			lost = append(lost, cur)
			continue
		}
		e.Seq = next
		stored[e.ID] = e
		accepted = true
	}
	if accepted {
		b.Seq = next
		l.boards[board] = b
	}
	return b.Seq, lost, nil
}

func (l *Log) BoardElements(board ident.ID, since int64) ([]Element, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Element
	for _, e := range l.elements[board] {
		if e.Seq > since {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b Element) int { return strings.Compare(a.ID, b.ID) })
	return out, l.boards[board].Seq
}

func (l *Log) BoardsCreatedBy(p ident.ID) []Board {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Board
	for _, b := range l.boards {
		if b.CreatedBy == p {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b Board) int { return a.Created.Compare(b.Created) })
	return out
}

// numberShort gives id its kind's next short id number; the caller holds mu.
func (l *Log) numberShort(id ident.ID) {
	k := id.Kind()
	l.shortLast[k]++
	n := l.shortLast[k]
	l.shortNum[id] = n
	if l.shortID[k] == nil {
		l.shortID[k] = map[uint64]ident.ID{}
	}
	l.shortID[k][n] = id
}

func (l *Log) ResolveID(_ context.Context, s string) (ident.ID, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k, n, err := ident.ParseShort(s)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNoShortID, err)
	}
	id, ok := l.shortID[k][n]
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrNoShortID, s)
	}
	return id, nil
}

func (l *Log) ShortID(_ context.Context, id ident.ID) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, ok := l.shortNum[id]
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrNoShortID, id)
	}
	return ident.FormatShort(id.Kind(), n), nil
}

func (l *Log) ShortIDs(_ context.Context, ids []ident.ID) (map[ident.ID]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[ident.ID]string{}
	for _, id := range ids {
		if n, ok := l.shortNum[id]; ok {
			out[id] = ident.FormatShort(id.Kind(), n)
		}
	}
	return out, nil
}
