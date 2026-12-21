package preview

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

// Bridge is the script a preview page loads to talk to the admin editor framing it.
//
//go:embed bridge.js
var Bridge []byte

// BridgeVersion is a short hash of Bridge, used as a cache-busting query.
var BridgeVersion = func() string {
	sum := sha256.Sum256(Bridge)
	return hex.EncodeToString(sum[:6])
}()
