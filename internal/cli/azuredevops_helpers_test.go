package cli

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

func azureInstallationIDForTest(repoID string) int64 {
	sum := sha256.Sum256([]byte(strings.TrimSpace(repoID)))
	n := binary.BigEndian.Uint64(sum[:8])
	n &= 0x7FFFFFFFFFFFFFFF
	if n == 0 {
		n = 1
	}
	return int64(n)
}
