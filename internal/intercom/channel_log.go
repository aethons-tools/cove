package intercom

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// The channel log (intercom slice 2): every squawk belongs to one channel and
// comes from one participant (a session, user or account id); who hears it —
// its audience — is decided by the poster at append and recorded as
// deliveries, so an inbox is simply the deliveries to a participant. It
// continues the legacy log (LegacyStore): seqs carry on from the legacy tail,
// and ids from both resolve. The channel registry and its policy live in
// internal/jam; this package only stores.

// Squawk is one immutable channel-log entry.
type Squawk struct {
	Seq     int64     `json:"seq"` // monotonic append order (across the legacy log too); assigned at Append
	ID      string    `json:"id"`
	Channel ident.ID  `json:"channel"`
	From    ident.ID  `json:"from"`
	Body    string    `json:"body"`
	At      time.Time `json:"at"`
	ReplyTo string    `json:"reply_to,omitempty"`
	// ContentType is ContentMarkdown (the default) or ContentPlain.
	ContentType string `json:"content_type"`
	// Origin and OriginRef name the surface an ingested squawk came from (a
	// connection and its ref), so egress never renders it back there; empty
	// for a squawk posted in Jam.
	Origin    ident.ID `json:"origin,omitempty"`
	OriginRef string   `json:"origin_ref,omitempty"`
	// Parts are typed parts beside the body (ask events today; see ask.go).
	Parts []Part `json:"parts,omitempty"`
}

// ErrInvalid is a squawk Prepare refuses (no body, channel or author, or a
// bad content type); ErrDuplicateID an id already in either log. Both are
// permanent: appending the same squawk again fails the same way.
var (
	ErrInvalid     = errors.New("intercom: invalid squawk")
	ErrDuplicateID = errors.New("intercom: duplicate squawk id")
)

// ChannelStat is one channel a participant has deliveries in, and the seq of
// the latest.
type ChannelStat struct {
	Channel ident.ID
	LastSeq int64
}

// Store is the channel log. Reads return ascending seq order; a limit <= 0
// is unbounded; a *Before seq <= 0 reads from the end.
type Store interface {
	// Append stores m (Prepare'd) and one delivery per audience member, in one
	// step. An id already in either log is refused.
	Append(m Squawk, audience []ident.ID) (Squawk, error)
	// GetAsk is an ask's current state; ListAsks the asks f selects, by
	// LastSeq ascending. An ask event's append folds it in the same step
	// (FoldAsk): a refused event appends nothing.
	GetAsk(id string) (Ask, bool)
	ListAsks(f AskFilter) []Ask
	// Blob metadata (attachments): CreateBlob records a pending upload; a
	// send's reference parts attach it atomically (FoldBlobs); DeleteBlob
	// removes a pending one (the sweep).
	CreateBlob(b Blob) error
	GetBlob(id ident.ID) (Blob, bool)
	PendingBlobsBefore(t time.Time) []Blob
	DeleteBlob(id ident.ID) error
	// Whiteboards: MergeElements applies the merge rule (Wins) per element
	// in one step, stamping the accepted ones with the board's next seq; lost
	// are the stored winners of the incoming elements that lost.
	CreateBoard(b Board) error
	GetBoard(id ident.ID) (Board, bool)
	ListBoards(channel ident.ID) []Board
	BoardsCreatedBy(p ident.ID) []Board
	MergeElements(board ident.ID, els []Element) (seq int64, lost []Element, err error)
	BoardElements(board ident.ID, since int64) ([]Element, int64)
	InboxSince(p ident.ID, afterSeq int64, limit int) []Squawk
	InboxBefore(p ident.ID, beforeSeq int64, limit int) []Squawk
	ChannelSince(ch ident.ID, afterSeq int64, limit int) []Squawk
	// ActivitySince and ActivityBefore page p's activity: the squawks p
	// authored or was delivered, in every channel.
	ActivitySince(p ident.ID, afterSeq int64, limit int) []Squawk
	ActivityBefore(p ident.ID, beforeSeq int64, limit int) []Squawk
	ChannelBefore(ch ident.ID, beforeSeq int64, limit int) []Squawk
	// ChannelBeforeErr is ChannelBefore with a failed read's error, where
	// ChannelBefore logs it and reads as none.
	ChannelBeforeErr(ch ident.ID, beforeSeq int64, limit int) ([]Squawk, error)
	// InboxChannels lists the channels p has deliveries in, sorted by id.
	InboxChannels(p ident.ID) []ChannelStat
	// ListSince reads the whole (new) log after a seq: the relays' feed.
	ListSince(afterSeq int64, limit int) []Squawk
	// ReadThread is the root (ID == rootID) and its direct replies.
	ReadThread(rootID string) []Squawk
	// SeqOf resolves an id from either log; SeenIDs lists ids with a prefix
	// from both (ingress dedupe).
	SeqOf(id string) (int64, bool)
	SeenIDs(prefix string) []string
	// TailSeq is the last seq appended to either log.
	TailSeq() (int64, bool)
	// CutoverSeq is the first seq of the new log: legacy squawks are below it.
	CutoverSeq() int64
	Close() error
	ShortIDs
}

// ShortIDs reads the short ids of blobs and boards
// (the architecture book's ids.md#short-ids): CreateBlob and
// CreateBoard number each in its kind, in the same step, and a number is
// never reused. ResolveID takes a blob's or board's short id and returns its
// full id; ShortID goes the other way. Either is ErrNoShortID when no blob or
// board has it, whatever its kind. ShortIDs is ShortID of many ids at once:
// each blob's or board's maps to its short id, and the others are left out.
type ShortIDs interface {
	ResolveID(ctx context.Context, s string) (ident.ID, error)
	ShortID(ctx context.Context, id ident.ID) (string, error)
	ShortIDs(ctx context.Context, ids []ident.ID) (map[ident.ID]string, error)
}

// ErrNoShortID reports that no blob or board has a short id or full id
// (ShortIDs).
var ErrNoShortID = errors.New("intercom: no blob or board with that id")

// Prepare validates m and assigns an ID, At and ContentType when unset; both
// backends call it.
func Prepare(m Squawk) (Squawk, error) {
	switch {
	case m.Body == "":
		return Squawk{}, fmt.Errorf("%w: empty body", ErrInvalid)
	case m.Channel == "":
		return Squawk{}, fmt.Errorf("%w: no channel", ErrInvalid)
	case m.From == "":
		return Squawk{}, fmt.Errorf("%w: no author", ErrInvalid)
	case !ValidContentType(m.ContentType):
		return Squawk{}, fmt.Errorf("%w: unsupported content type %q", ErrInvalid, m.ContentType)
	}
	if err := validateParts(m.Parts); err != nil {
		return Squawk{}, err
	}
	if m.At.IsZero() {
		m.At = time.Now()
	}
	if m.ID == "" {
		m.ID = newID(m.At)
	}
	if m.ContentType == "" {
		m.ContentType = ContentMarkdown
	}
	return m, nil
}
