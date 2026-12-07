// Package idgen makes short random identifiers for stored rows.
package idgen

import (
	"crypto/rand"
	"encoding/hex"
)

// New returns a short random identifier with a prefix.
func New(prefix string) string {
	var b [8]byte
	rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}
