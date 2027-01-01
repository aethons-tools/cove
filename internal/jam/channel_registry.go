package jam

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// The channel registry (intercom slice 2a): a channel is a conversation,
// owned by the intercom as a row — id, project, kind, key, status, bindings,
// members — whose meaning its source (the kind) supplies. Rooms (kind "room")
// are what roster channels became. The kinds are the conversation model's
// (the architecture book's intercom.md#enabling-it): a dm or a
// group (what chats became, by member count), a room, and a unit of work's
// log. A session's own channel, which an older Jam made, is archived at
// serve start (Intercom.Reconcile) and never made again. See
// docs/superpowers/specs/2026-10-06-intercom-slice2-channels-design.md.

// SourceKind is a channel's kind: what the conversation is anchored to, and
// so the channel source that owns its policy.
type SourceKind string

const (
	SourceDM    SourceKind = "dm"    // exactly two members, fixed
	SourceGroup SourceKind = "group" // three or more members, fixed
	SourceRoom  SourceKind = "room"  // a topic, named per project
	// SourceWork is a unit of work's log: keyed "<connection id>/<issue
	// key>", bound to the issue; its current worker is Channel.Worker.
	SourceWork SourceKind = "work"
	// SourceSession is a session's own channel, keyed by its session id, as
	// an older Jam made one: archived at serve start (Intercom.Reconcile),
	// its history readable by its members, and never made again.
	SourceSession SourceKind = "session"
)

var sourceKinds = []SourceKind{SourceDM, SourceGroup, SourceRoom, SourceWork, SourceSession}

// Legacy kinds: a chat (now a dm or a group, by its member count) and a
// ticket channel (now a work log), as an older Jam stored them.
const (
	legacyChat   SourceKind = "chat"
	legacyTicket SourceKind = "ticket"
)

// chatKind is the kind of the fixed-member conversation of n members: a dm
// for two, a group for more.
func chatKind(n int) SourceKind {
	if n <= 2 {
		return SourceDM
	}
	return SourceGroup
}

// IsChat reports whether k is a fixed-member conversation (a dm or a group).
func IsChat(k SourceKind) bool { return k == SourceDM || k == SourceGroup }

// upgradeKind reads a channel stored by an older Jam (a config snapshot) in
// today's kinds: a chat, keyed by its comma-joined members, becomes a dm or
// a group; a ticket channel becomes a work log.
func upgradeKind(c Channel) Channel {
	switch c.Kind {
	case legacyChat:
		c.Kind = chatKind(len(strings.Split(c.Key, ",")))
	case legacyTicket:
		c.Kind = SourceWork
	}
	return c
}

// WakeMode is which messages of a conversation wake a session member:
// WakeNamed only those that name it (the default), WakeAll every one. It is
// stored with the membership, and wake-on reads it for rooms.
type WakeMode string

const (
	WakeNamed WakeMode = "named"
	WakeAll   WakeMode = "all"
)

// StatusArchived is a channel that ended: its history stays readable, it
// accepts no posts or joins, and its key and bindings are free again.
const StatusArchived Status = "archived"

// BindingMode says which ways a binding carries a channel: BindBoth renders
// to the surface and ingests from it (so a (connection, ref) has at most one
// live BindBoth binding); BindEgress only renders (e.g. a chat shown as an
// @-mention on a ticket that belongs to another channel).
type BindingMode string

const (
	BindBoth   BindingMode = "both"
	BindEgress BindingMode = "egress"
)

// Binding is a surface a channel is rendered on: a ref (a tracker issue's
// key) on a connection. A room binds nothing.
type Binding struct {
	ConnectionID ident.ID    `json:"connection_id"`
	Ref          string      `json:"ref"`
	Mode         BindingMode `json:"mode"`
}

// Channel is one conversation. Key identifies it within its project and kind
// (live channels only); Label is how it is shown. Worker is a work log's
// current worker: the session that holds the unit now ("" when none).
// ResumedAt is the last Resume of its agent-to-agent limit: messages from
// before it never count toward the next trip (conversations.adoc#rate-limit).
type Channel struct {
	ID        ident.ID   `json:"id"`
	ProjectID ident.ID   `json:"project_id"`
	Kind      SourceKind `json:"kind"`
	Key       string     `json:"key"`
	Label     string     `json:"label"`
	Status    Status     `json:"status"`
	Bindings  []Binding  `json:"bindings,omitempty"`
	Worker    ident.ID   `json:"worker,omitempty"`
	ResumedAt time.Time  `json:"resumed_at,omitzero"`
}

// ChannelMember is one membership of a participant (a session, user or
// account id; grandfathered session ids included) in a channel, from the log
// position it joined at. Left reports that it ended, at LeftSeq (a seq of 0
// is a real position: the start of an empty log). Wake is the membership's
// wake mode (WakeNamed unless set).
type ChannelMember struct {
	ParticipantID ident.ID `json:"participant_id"`
	JoinedSeq     int64    `json:"joined_seq"`
	Left          bool     `json:"left,omitempty"`
	LeftSeq       int64    `json:"left_seq,omitempty"`
	Wake          WakeMode `json:"wake,omitempty"`
}

var (
	ErrChannelNotFound = errors.New("channel not found")
	ErrChannelExists   = errors.New("a live channel with that key already exists")
	ErrBindingTaken    = errors.New("binding already belongs to another channel")
)

// ChannelStore is the Store's channel registry. CreateChannel mints the id
// when it is empty; Get* include archived channels; By* lookups and List*
// see live ones only. Returned values are copies.
type ChannelStore interface {
	CreateChannel(c Channel) (Channel, error)
	GetChannel(id ident.ID) (Channel, bool)
	ChannelByKey(project ident.ID, kind SourceKind, key string) (Channel, bool)
	// ChannelByBinding is the live channel holding the BindBoth binding
	// (conn, ref): where ingress from that surface goes.
	ChannelByBinding(conn ident.ID, ref string) (Channel, bool)
	// ListChannels returns a project's live channels of kind, sorted by key.
	ListChannels(project ident.ID, kind SourceKind) []Channel
	RenameChannel(id ident.ID, key, label string) error
	SetChannelBindings(id ident.ID, bs []Binding) error
	// SetChannelWorker records work log id's current worker ("" for none).
	SetChannelWorker(id, worker ident.ID) error
	// SetChannelResumed records the last Resume of id's agent-to-agent limit.
	SetChannelResumed(id ident.ID, at time.Time) error
	// ArchiveChannel ends a channel (ErrRemoved if it already has).
	ArchiveChannel(id ident.ID) error
	// ReopenChannel makes an archived channel live again, members and
	// history intact (a no-op on a live one); ErrChannelExists or
	// ErrBindingTaken when a live channel took its key or a binding meanwhile.
	ReopenChannel(id ident.ID) error

	// JoinChannel makes p a member from seq on (a no-op while it is one);
	// LeaveChannel ends its membership at seq (a no-op when it is none).
	JoinChannel(ch, p ident.ID, seq int64) error
	LeaveChannel(ch, p ident.ID, seq int64) error
	// SetChannelWake sets current member p's wake mode in ch.
	SetChannelWake(ch, p ident.ID, w WakeMode) error
	// ChannelMembers returns ch's current members, sorted by participant.
	ChannelMembers(ch ident.ID) []ChannelMember
	// ChannelsOf returns the channels p is currently a member of, sorted.
	ChannelsOf(p ident.ID) []ident.ID

	// ChannelReads is how far p has read each channel (the /app/user unread
	// cursor: a seq); CommitChannelRead moves one forward only.
	ChannelReads(p ident.ID) map[ident.ID]int64
	CommitChannelRead(p, ch ident.ID, seq int64) error
}

// ---- reads ----

func (m *memState) GetChannel(id ident.ID) (Channel, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.channels[id]
	return copyChannel(c), ok
}

func (m *memState) ChannelByKey(project ident.ID, kind SourceKind, key string) (Channel, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.liveChannelByKey(project, kind, key)
	return copyChannel(c), ok
}

func (m *memState) ChannelByBinding(conn ident.ID, ref string) (Channel, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.ingressHolder(Binding{ConnectionID: conn, Ref: ref, Mode: BindBoth})
	return copyChannel(c), ok
}

func (m *memState) ListChannels(project ident.ID, kind SourceKind) []Channel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Channel
	for _, c := range m.channels {
		if c.ProjectID == project && c.Kind == kind && c.Status == StatusLive {
			out = append(out, copyChannel(c))
		}
	}
	slices.SortFunc(out, func(a, b Channel) int { return cmp.Compare(a.Key, b.Key) })
	return out
}

func (m *memState) ChannelMembers(ch ident.ID) []ChannelMember {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ChannelMember
	for _, ms := range m.chanMembers[ch] {
		if !ms.Left {
			out = append(out, ms)
		}
	}
	slices.SortFunc(out, func(a, b ChannelMember) int {
		return cmp.Or(cmp.Compare(a.ParticipantID, b.ParticipantID), cmp.Compare(a.JoinedSeq, b.JoinedSeq))
	})
	return out
}

func (m *memState) ChannelsOf(p ident.ID) []ident.ID {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ident.ID
	for ch := range m.chanMembers {
		if _, ok := m.currentMember(ch, p); ok {
			out = append(out, ch)
		}
	}
	slices.Sort(out)
	return out
}

func (m *memState) ChannelReads(p ident.ID) map[ident.ID]int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[ident.ID]int64{}
	for ch, seq := range m.reads[p] {
		out[ch] = seq
	}
	return out
}

// applyChannelRead records a read cursor, forward only. Caller holds mu.
func (m *memState) applyChannelRead(p, ch ident.ID, seq int64) {
	if m.reads[p] == nil {
		m.reads[p] = map[ident.ID]int64{}
	}
	m.reads[p][ch] = max(m.reads[p][ch], seq)
}

func (fs *MemStore) CommitChannelRead(p, ch ident.ID, seq int64) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.applyChannelRead(p, ch, seq)
	return nil
}

// liveChannelByKey finds the live channel (project, kind, key). Caller holds mu.
func (m *memState) liveChannelByKey(project ident.ID, kind SourceKind, key string) (Channel, bool) {
	for _, c := range m.channels {
		if c.ProjectID == project && c.Kind == kind && c.Key == key && c.Status == StatusLive {
			return c, true
		}
	}
	return Channel{}, false
}

// ingressHolder finds the live channel holding BindBoth binding b. Caller holds mu.
func (m *memState) ingressHolder(b Binding) (Channel, bool) {
	for _, c := range m.channels {
		if c.Status != StatusLive {
			continue
		}
		for _, x := range c.Bindings {
			if x.Mode == BindBoth && x.ConnectionID == b.ConnectionID && x.Ref == b.Ref {
				return c, true
			}
		}
	}
	return Channel{}, false
}

// currentMember is p's open membership row in ch (its index). Caller holds mu.
func (m *memState) currentMember(ch, p ident.ID) (int, bool) {
	for i, ms := range m.chanMembers[ch] {
		if ms.ParticipantID == p && !ms.Left {
			return i, true
		}
	}
	return 0, false
}

// boundConnection reports whether a live channel binds conn. Caller holds mu.
func (m *memState) boundConnection(conn ident.ID) (Channel, bool) {
	for _, c := range m.channels {
		if c.Status == StatusLive && slices.ContainsFunc(c.Bindings, func(b Binding) bool { return b.ConnectionID == conn }) {
			return c, true
		}
	}
	return Channel{}, false
}

// ---- prepare (validate; never mutate) ----

// prepareCreateChannel validates c as a new live channel and mints its id
// when empty. Caller holds mu.
func (m *memState) prepareCreateChannel(c Channel) (Channel, error) {
	return m.prepareChannel(c, false)
}

// prepareRestoreChannel is prepareCreateChannel for a restore, which keeps
// the bindings an older Jam stored for Discord: a room's, and any on a
// discord connection. Caller holds mu.
func (m *memState) prepareRestoreChannel(c Channel) (Channel, error) {
	return m.prepareChannel(c, true)
}

func (m *memState) prepareChannel(c Channel, restore bool) (Channel, error) {
	c = copyChannel(c)
	id, err := m.newEntityID(c.ID, ident.Channel)
	if err != nil {
		return Channel{}, err
	}
	if _, ok := m.channels[id]; ok {
		return Channel{}, fmt.Errorf("%w: id %s", ErrChannelExists, id)
	}
	c.ID, c.Status = id, StatusLive
	if _, ok := m.liveProjectByID(c.ProjectID); !ok {
		return Channel{}, fmt.Errorf("%w: %s", ErrProjectNotFound, c.ProjectID)
	}
	if !slices.Contains(sourceKinds, c.Kind) {
		return Channel{}, fmt.Errorf("channel: unknown kind %q", c.Kind)
	}
	if err := m.checkChannelKey(c.ProjectID, c.Kind, c.Key, c.ID); err != nil {
		return Channel{}, err
	}
	check := m.checkBindings
	if restore {
		check = m.checkStoredBindings
	}
	if err := check(c.Kind, c.Bindings, c.ID); err != nil {
		return Channel{}, err
	}
	return c, nil
}

func (m *memState) checkChannelKey(project ident.ID, kind SourceKind, key string, self ident.ID) error {
	if key == "" {
		return fmt.Errorf("channel: key is required")
	}
	if o, ok := m.liveChannelByKey(project, kind, key); ok && o.ID != self {
		return fmt.Errorf("%w: %s %q", ErrChannelExists, kind, key)
	}
	return nil
}

// checkBindings checks bs as the bindings of a channel of kind: a room binds
// nothing, and a binding is on a live connection of a binding kind, once,
// holding ingress no other channel holds.
func (m *memState) checkBindings(kind SourceKind, bs []Binding, self ident.ID) error {
	if kind == SourceRoom && len(bs) > 0 {
		return fmt.Errorf("channel: a room binds nothing; it lives only in Jam")
	}
	return m.checkBindingsOn(bs, self, bindingKinds)
}

// checkStoredBindings is checkBindings for what an older Jam stored: a room
// may bind, and a binding may be on a discord connection.
func (m *memState) checkStoredBindings(_ SourceKind, bs []Binding, self ident.ID) error {
	return m.checkBindingsOn(bs, self, append([]string{DiscordKind}, bindingKinds...))
}

func (m *memState) checkBindingsOn(bs []Binding, self ident.ID, kinds []string) error {
	for i, b := range bs {
		if b.Ref == "" {
			return fmt.Errorf("channel: binding ref is required")
		}
		if b.Mode != BindBoth && b.Mode != BindEgress {
			return fmt.Errorf("channel: unknown binding mode %q", b.Mode)
		}
		c, err := m.liveConnection(b.ConnectionID)
		if err != nil {
			return err
		}
		if !slices.Contains(kinds, c.Kind) {
			return fmt.Errorf("channel: connection %q is a %s connection; a binding is on one of %v", c.Name, c.Kind, kinds)
		}
		if slices.ContainsFunc(bs[:i], func(x Binding) bool { return x.ConnectionID == b.ConnectionID && x.Ref == b.Ref }) {
			return fmt.Errorf("channel: binding %s on %s given twice", b.Ref, b.ConnectionID)
		}
		if b.Mode != BindBoth {
			continue
		}
		if o, ok := m.ingressHolder(b); ok && o.ID != self {
			return fmt.Errorf("%w: %s on %s is %s %q's", ErrBindingTaken, b.Ref, b.ConnectionID, o.Kind, o.Key)
		}
	}
	return nil
}

// liveChannel is the live channel id. Caller holds mu.
func (m *memState) liveChannel(id ident.ID) (Channel, error) {
	c, ok := m.channels[id]
	switch {
	case !ok:
		return Channel{}, fmt.Errorf("%w: %s", ErrChannelNotFound, id)
	case c.Status != StatusLive:
		return Channel{}, fmt.Errorf("%w: channel %s", ErrRemoved, id)
	}
	return copyChannel(c), nil
}

func (m *memState) prepareRenameChannel(id ident.ID, key, label string) (Channel, error) {
	c, err := m.liveChannel(id)
	if err != nil {
		return Channel{}, err
	}
	if err := m.checkChannelKey(c.ProjectID, c.Kind, key, id); err != nil {
		return Channel{}, err
	}
	c.Key, c.Label = key, label
	return c, nil
}

func (m *memState) prepareSetChannelBindings(id ident.ID, bs []Binding) (Channel, error) {
	c, err := m.liveChannel(id)
	if err != nil {
		return Channel{}, err
	}
	if err := m.checkBindings(c.Kind, bs, id); err != nil {
		return Channel{}, err
	}
	c.Bindings = slices.Clone(bs)
	return c, nil
}

func (m *memState) prepareSetChannelWorker(id, worker ident.ID) (Channel, error) {
	c, err := m.liveChannel(id)
	if err != nil {
		return Channel{}, err
	}
	if c.Kind != SourceWork && worker != "" {
		return Channel{}, fmt.Errorf("channel: a %s has no worker", c.Kind)
	}
	c.Worker = worker
	return c, nil
}

func (m *memState) prepareSetChannelResumed(id ident.ID, at time.Time) (Channel, error) {
	c, err := m.liveChannel(id)
	if err != nil {
		return Channel{}, err
	}
	c.ResumedAt = at
	return c, nil
}

func (m *memState) prepareArchiveChannel(id ident.ID) (Channel, error) {
	c, err := m.liveChannel(id)
	if err != nil {
		return Channel{}, err
	}
	c.Status = StatusArchived
	return c, nil
}

func (m *memState) prepareReopenChannel(id ident.ID) (Channel, error) {
	c, ok := m.channels[id]
	if !ok {
		return Channel{}, fmt.Errorf("%w: %s", ErrChannelNotFound, id)
	}
	c = copyChannel(c)
	if c.Kind == SourceRoom {
		c.Bindings = nil // what an older Jam stored: a room binds nothing
	}
	if _, live := m.liveProjectByID(c.ProjectID); !live {
		return Channel{}, fmt.Errorf("%w: %s", ErrProjectNotFound, c.ProjectID)
	}
	if err := m.checkChannelKey(c.ProjectID, c.Kind, c.Key, c.ID); err != nil {
		return Channel{}, err
	}
	if err := m.checkBindings(c.Kind, c.Bindings, c.ID); err != nil {
		return Channel{}, err
	}
	c.Status = StatusLive
	return c, nil
}

// prepareJoinChannel validates a join; join is false when p already is a
// member (a no-op). Caller holds mu.
func (m *memState) prepareJoinChannel(ch, p ident.ID) (join bool, err error) {
	if _, err := m.liveChannel(ch); err != nil {
		return false, err
	}
	if p == "" {
		return false, fmt.Errorf("channel: participant is required")
	}
	_, member := m.currentMember(ch, p)
	return !member, nil
}

// prepareLeaveChannel reports whether p has a membership in ch to end.
func (m *memState) prepareLeaveChannel(ch, p ident.ID) (bool, error) {
	if _, ok := m.channels[ch]; !ok {
		return false, fmt.Errorf("%w: %s", ErrChannelNotFound, ch)
	}
	_, member := m.currentMember(ch, p)
	return member, nil
}

// prepareSetChannelWake validates a wake mode for p's membership of ch.
func (m *memState) prepareSetChannelWake(ch, p ident.ID, w WakeMode) error {
	if _, ok := m.channels[ch]; !ok {
		return fmt.Errorf("%w: %s", ErrChannelNotFound, ch)
	}
	if w != WakeNamed && w != WakeAll {
		return fmt.Errorf("channel: unknown wake mode %q", w)
	}
	if _, member := m.currentMember(ch, p); !member {
		return fmt.Errorf("channel: %s is not a member of %s", p, ch)
	}
	return nil
}

// ---- apply ----

func (m *memState) applyPutChannel(c Channel) {
	m.channels[c.ID] = copyChannel(c)
	m.shorts.assign(c.ID, ident.Channel)
}

// applyJoinChannel opens a membership; a row that joined at the same seq
// (left and rejoined with nothing between) is reopened instead.
func (m *memState) applyJoinChannel(ch, p ident.ID, seq int64) {
	m.shorts.assign(p, ident.Kind(participantKind(p)))
	for i, ms := range m.chanMembers[ch] {
		if ms.ParticipantID == p && ms.JoinedSeq == seq {
			m.chanMembers[ch][i].Left, m.chanMembers[ch][i].LeftSeq = false, 0
			return
		}
	}
	m.chanMembers[ch] = append(m.chanMembers[ch], ChannelMember{ParticipantID: p, JoinedSeq: seq, Wake: WakeNamed})
}

func (m *memState) applySetChannelWake(ch, p ident.ID, w WakeMode) {
	if i, ok := m.currentMember(ch, p); ok {
		m.chanMembers[ch][i].Wake = w
	}
}

func (m *memState) applyLeaveChannel(ch, p ident.ID, seq int64) {
	if i, ok := m.currentMember(ch, p); ok {
		m.chanMembers[ch][i].Left = true
		m.chanMembers[ch][i].LeftSeq = max(seq, m.chanMembers[ch][i].JoinedSeq)
	}
}

// applyDropProjectChannels removes a removed project's channels and their
// memberships (the project's rows cascade the same way in Postgres).
// applyArchiveProjectChannels archives a removed project's live channels:
// their history stays readable. Caller holds mu.
func (m *memState) applyArchiveProjectChannels(project ident.ID) {
	for id, c := range m.channels {
		if c.ProjectID == project && c.Status == StatusLive {
			c.Status = StatusArchived
			m.channels[id] = c
		}
	}
}

// projectChannels lists project's live channels. Caller holds mu.
func (m *memState) projectChannels(project ident.ID) []Channel {
	var out []Channel
	for _, c := range m.channels {
		if c.ProjectID == project && c.Status == StatusLive {
			out = append(out, copyChannel(c))
		}
	}
	return out
}

func copyChannel(c Channel) Channel {
	c.Bindings = slices.Clone(c.Bindings)
	return c
}

// ---- MemStore ----

func (fs *MemStore) CreateChannel(c Channel) (Channel, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	c, err := fs.prepareCreateChannel(c)
	if err != nil {
		return Channel{}, err
	}
	fs.applyPutChannel(c)
	return copyChannel(c), nil
}

func (fs *MemStore) RenameChannel(id ident.ID, key, label string) error {
	return fs.putChannelWith(func() (Channel, error) { return fs.prepareRenameChannel(id, key, label) })
}

func (fs *MemStore) SetChannelBindings(id ident.ID, bs []Binding) error {
	return fs.putChannelWith(func() (Channel, error) { return fs.prepareSetChannelBindings(id, bs) })
}

func (fs *MemStore) SetChannelWorker(id, worker ident.ID) error {
	return fs.putChannelWith(func() (Channel, error) { return fs.prepareSetChannelWorker(id, worker) })
}

func (fs *MemStore) SetChannelResumed(id ident.ID, at time.Time) error {
	return fs.putChannelWith(func() (Channel, error) { return fs.prepareSetChannelResumed(id, at) })
}

func (fs *MemStore) ArchiveChannel(id ident.ID) error {
	return fs.putChannelWith(func() (Channel, error) { return fs.prepareArchiveChannel(id) })
}

func (fs *MemStore) ReopenChannel(id ident.ID) error {
	return fs.putChannelWith(func() (Channel, error) { return fs.prepareReopenChannel(id) })
}

func (fs *MemStore) putChannelWith(prepare func() (Channel, error)) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	c, err := prepare()
	if err != nil {
		return err
	}
	fs.applyPutChannel(c)
	return nil
}

func (fs *MemStore) JoinChannel(ch, p ident.ID, seq int64) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	join, err := fs.prepareJoinChannel(ch, p)
	if err != nil || !join {
		return err
	}
	fs.applyJoinChannel(ch, p, seq)
	return nil
}

func (fs *MemStore) LeaveChannel(ch, p ident.ID, seq int64) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	leave, err := fs.prepareLeaveChannel(ch, p)
	if err != nil || !leave {
		return err
	}
	fs.applyLeaveChannel(ch, p, seq)
	return nil
}

func (fs *MemStore) SetChannelWake(ch, p ident.ID, w WakeMode) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.prepareSetChannelWake(ch, p, w); err != nil {
		return err
	}
	fs.applySetChannelWake(ch, p, w)
	return nil
}
