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

// NormalizeCardId turns a scanned or typed card id into the stored XXXX-XXXX-XXXX form. It ignores case,
// spaces and dashes and maps the characters Crockford base32 leaves out (O → 0, I and L → 1).
// ok is false if the input cannot be a card id.
func NormalizeCardId(input string) (string, bool) {
	var raw strings.Builder
	for _, r := range strings.ToUpper(input) {
		switch r {
		case ' ', '-', '\t', '\n', '\r':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if !strings.ContainsRune(idAlphabet, r) {
			return "", false
		}
		raw.WriteRune(r)
	}

	s := raw.String()
	if len(s) != idLength {
		return "", false
	}

	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i > 0 && i%idGroupSize == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(s[i])
	}
	return b.String(), true
}
