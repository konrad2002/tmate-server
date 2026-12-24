// Package card builds digital membership cards (Apple Wallet passes and Google Wallet save links).
// It has no database access: the caller passes in the card id and the data to print.
package card

import (
	"crypto/rand"
	"strings"
)

// Crockford base32: no I, L, O, U, so the id is easy to read out and type.
const idAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

const (
	idLength    = 12 // 60 bits of randomness
	idGroupSize = 4
)

// NewCardId returns a random card id formatted as XXXX-XXXX-XXXX.
func NewCardId() (string, error) {
	raw := make([]byte, idLength)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}

	var b strings.Builder
	for i, v := range raw {
		if i > 0 && i%idGroupSize == 0 {
			b.WriteByte('-')
		}
		// 256 is a multiple of 32, so the modulo does not bias the result
		b.WriteByte(idAlphabet[int(v)%len(idAlphabet)])
	}
	return b.String(), nil
}
