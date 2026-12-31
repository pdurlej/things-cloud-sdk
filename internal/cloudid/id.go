// Package cloudid handles the two identifier formats in Things histories.
package cloudid

import (
	"bytes"
	"crypto/sha1"
	"math/big"
	"slices"
	"strings"

	"github.com/google/uuid"
)

func New() string {
	id := uuid.New()
	return encode(id[:])
}

// Canonical joins pre-migration history to later updates of the same object.
// Things derives these identifiers from the exact string (including case and
// the heading prefix). SHA-1 here is a wire format, not a security primitive.
func Canonical(id string) string {
	if len(id) != 36 && len(id) != 48 {
		return id
	}
	raw := strings.TrimPrefix(id, "ACTIONGROUP-")
	if len(raw) != 36 || uuid.Validate(raw) != nil {
		return id
	}
	sum := sha1.Sum([]byte(id))
	b := sum[:16]
	return strings.Repeat("1", len(b)-len(bytes.TrimLeft(b, "\x00"))) + encode(b)
}

// IDs is for newly decoded relationship arrays only.
func IDs(ids []string) []string {
	for i, id := range ids {
		ids[i] = Canonical(id)
	}
	return ids
}

func encode(b []byte) string {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	n, base, rem := new(big.Int).SetBytes(b), big.NewInt(58), new(big.Int)
	var out []byte
	for n.Sign() > 0 {
		n.DivMod(n, base, rem)
		out = append(out, alphabet[rem.Int64()])
	}
	slices.Reverse(out)
	return string(out)
}
