package managerpb

// Protocol is the Studio Manager protocol version: the manager sends it in
// Hello and Jam refuses a stream whose protocol differs. Bump it on any change
// a manager and Jam must agree on (this proto, or the JSON payloads in
// internal/jam/managers/wire); the build version alone never refuses a stream.
const Protocol uint32 = 1
