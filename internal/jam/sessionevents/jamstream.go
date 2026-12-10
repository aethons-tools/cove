package sessionevents

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// JamStreamID is the stream that holds the events Jam itself records for
// actorID (Ingest.Record), such as its session assistant's calls: a cove
// numbers its own streams' seqs, so Jam can't add to them. The id is derived
// from the actor, so it is the same across restarts and never a cove's
// (a cove's is random; Ingest.Append refuses this one).
func JamStreamID(actorID string) string {
	sum := sha256.Sum256([]byte("jam-stream\x00" + actorID))
	return hex.EncodeToString(sum[:16])
}

// IsJamStream reports whether streamID is actorID's Jam stream. It is never
// the session's newest stream (the one its Thinking tab follows), and it has
// no turns.
func IsJamStream(actorID, streamID string) bool { return streamID == JamStreamID(actorID) }

// CoveStreams is streams without actorID's Jam stream, in the same order.
func CoveStreams(actorID string, streams []StreamInfo) []StreamInfo {
	out := make([]StreamInfo, 0, len(streams))
	for _, s := range streams {
		if !IsJamStream(actorID, s.StreamID) {
			out = append(out, s)
		}
	}
	return out
}

// Record persists raw, a line Jam writes about actorID's session, as the next
// event of its Jam stream (turn 0, observed at), then publishes it.
func (in *Ingest) Record(actorID string, stamp Stamp, at time.Time, raw []byte) (Event, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	k := streamKey{actorID, JamStreamID(actorID)}
	hw, ok := in.hw[k]
	if !ok {
		var err error
		if hw, err = in.store.HighWater(actorID, k.stream); err != nil {
			return Event{}, err
		}
	}
	e := Event{ActorID: actorID, StreamID: k.stream, Seq: hw + 1, Kind: KindEvent, ObservedAt: at, ReceivedAt: in.now(),
		Raw: append([]byte(nil), raw...), Stamp: stamp, Index: DeriveIndex(raw)}
	if err := in.store.Append(e); err != nil {
		return Event{}, err
	}
	in.hw[k] = e.Seq
	in.hub.Publish(e)
	return e, nil
}
