package attachpb

// A studio that will not serve an OpenTunnel (the port is not on its
// allow-list, or nothing answers on it) still dials back and claims the id,
// then refuses: open{id}, then close{reason}, on a Tunnel stream whose
// metadata carries MDTunnelRefused. The header tells Jam to read the close
// before it splices, so it answers at once instead of waiting out the
// dial-back; a studio agent that predates it just never dials back.
const (
	MDTunnelRefused = "x-jam-tunnel-refused"

	// TunnelReasonNotExposed is the close reason for a port the studio does
	// not allow.
	TunnelReasonNotExposed = "port not exposed"
	// TunnelReasonNotAnswering starts the close reason for an allowed port
	// whose local dial failed (the rest is the dial error).
	TunnelReasonNotAnswering = "not answering"
)
