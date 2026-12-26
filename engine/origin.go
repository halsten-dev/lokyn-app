package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const maxOriginLength = 500

// shortenOrigin limits the text of an origin, which can be a whole table and is
// repeated in every use. The hash makes a change past the limit count.
func shortenOrigin(text string) string {
	if len(text) <= maxOriginLength {
		return text
	}
	hash := sha256.Sum256([]byte(text))
	return strings.ToValidUTF8(text[:maxOriginLength], "") + "… " + hex.EncodeToString(hash[:])
}
