package ident

import (
	"fmt"
	"math/bits"
	"strings"
)

// Short ids (metafore/books/architecture/usage/jam/ids.md#short-ids): a kind's
// prefix, "_", two or more letters and four digits, such as "chn_aa0042",
// numbered from 1 in the order the store makes the things of a kind.

// shortKinds are the kinds whose things have no unique name, so short ids.
var shortKinds = map[Kind]bool{Channel: true, Session: true, Account: true, Blob: true, Board: true, AppToken: true}

// ShortKinds lists the kinds with short ids.
func ShortKinds() []Kind { return []Kind{Channel, Session, Account, Blob, Board, AppToken} }

// HasShort reports whether things of kind k have short ids.
func HasShort(k Kind) bool { return shortKinds[k] }

// shortLetters are the letters of a short id: alphabet's letters, so no i, l,
// o or u. They ascend in ASCII, so short ids of one length sort as numbers.
const shortLetters = "abcdefghjkmnpqrstvwxyz"

const (
	shortBase   = uint64(len(shortLetters)) // 22
	shortDigits = 4
	shortPerRun = 9999 // 0001 to 9999 for each run of letters
)

// FormatShort is the short id of the nth thing of kind k, counting from 1. It
// panics for a kind without short ids or n = 0 (programming errors).
func FormatShort(k Kind, n uint64) string {
	if !shortKinds[k] {
		panic("ident: kind " + string(k) + " has no short ids")
	}
	if n == 0 {
		panic("ident: short id number 0")
	}
	run, digits := (n-1)/shortPerRun, (n-1)%shortPerRun+1
	// run counts the letter strings: the 22² of two letters, then the 22³ of
	// three, and so on.
	width, size := 2, shortBase*shortBase
	for run >= size {
		run -= size
		width++
		hi, lo := bits.Mul64(size, shortBase)
		if hi != 0 {
			break // run < 2⁶⁴ ≤ size·22: this width holds it
		}
		size = lo
	}
	letters := make([]byte, width)
	for i := width - 1; i >= 0; i-- {
		letters[i] = shortLetters[run%shortBase]
		run /= shortBase
	}
	return fmt.Sprintf("%s_%s%04d", k, letters, digits)
}

// ParseShort reads s as a short id, returning its kind and number. It reads
// any case, and 0 for o and 1 for i or l in the digits.
func ParseShort(s string) (Kind, uint64, error) {
	bad := func(why string) (Kind, uint64, error) {
		return "", 0, fmt.Errorf("ident: %q is not a short id: %s", s, why)
	}
	p, body, ok := strings.Cut(strings.ToLower(s), "_")
	k := Kind(p)
	if !ok || !shortKinds[k] {
		return bad("no kind with short ids")
	}
	if len(body) < 2+shortDigits {
		return bad("too short")
	}
	letters, digitText := body[:len(body)-shortDigits], body[len(body)-shortDigits:]
	var digits uint64
	for i := 0; i < len(digitText); i++ {
		c := digitText[i]
		switch c {
		case 'o':
			c = '0'
		case 'i', 'l':
			c = '1'
		}
		if c < '0' || c > '9' {
			return bad("malformed digits")
		}
		digits = digits*10 + uint64(c-'0')
	}
	if digits == 0 {
		return bad("digits 0000")
	}
	// run is the letters' value plus the counts of every shorter width.
	var run, offset uint64
	size := shortBase * shortBase
	for w := 2; ; w++ {
		if w == len(letters) {
			break
		}
		var carry uint64
		if offset, carry = bits.Add64(offset, size, 0); carry != 0 {
			return bad("out of range")
		}
		hi, lo := bits.Mul64(size, shortBase)
		if hi != 0 {
			return bad("out of range")
		}
		size = lo
	}
	for i := 0; i < len(letters); i++ {
		v := strings.IndexByte(shortLetters, letters[i])
		if v < 0 {
			return bad("malformed letters")
		}
		hi, lo := bits.Mul64(run, shortBase)
		if hi != 0 {
			return bad("out of range")
		}
		var carry uint64
		if run, carry = bits.Add64(lo, uint64(v), 0); carry != 0 {
			return bad("out of range")
		}
	}
	var carry uint64
	if run, carry = bits.Add64(run, offset, 0); carry != 0 {
		return bad("out of range")
	}
	hi, n := bits.Mul64(run, shortPerRun)
	if hi != 0 {
		return bad("out of range")
	}
	if n, carry = bits.Add64(n, digits, 0); carry != 0 {
		return bad("out of range")
	}
	return k, n, nil
}

// IsShort reports whether s reads as a short id (ParseShort).
func IsShort(s string) bool {
	_, _, err := ParseShort(s)
	return err == nil
}
