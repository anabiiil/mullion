package projectfile

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// CommandsHash identifies the setup list: the hex SHA-256 of every
// command, each prefixed with its length so that ["ab", "c"] and
// ["a", "bc"] differ. Nothing else in the file is included, so editing a
// domain or a worker does not make `mullion up` ask for the setup again.
// A file without setup commands still has a (fixed) hash.
func (f *File) CommandsHash() string {
	h := sha256.New()
	h.Write([]byte("mullion-setup-v1\x00"))
	var n [8]byte
	for _, c := range f.Setup {
		binary.BigEndian.PutUint64(n[:], uint64(len(c)))
		h.Write(n[:])
		h.Write([]byte(c))
	}
	return hex.EncodeToString(h.Sum(nil))
}
