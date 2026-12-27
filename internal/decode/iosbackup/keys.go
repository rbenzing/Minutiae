package iosbackup

import (
	"errors"
	"fmt"
	"slices"

	"github.com/rbenzing/minutiae/internal/decode/plist"
	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
)

// ErrNoKeys: Manifest.plist holds no usable key bag.
var ErrNoKeys = errors.New("iosbackup: no usable key bag in Manifest.plist")

// maxFileRecord bounds the file record of one Files row. A real one has about 1 KB, more with extended attributes; decoded,
// a record of this size stays far below the memory the whole backup may take.
const maxFileRecord = 256 << 10

// KeyMaterial are the wrapped keys of an encrypted backup, as Manifest.plist stores them.
type KeyMaterial struct {
	KeyBag      []byte
	ManifestKey []byte // nil when there is none: Manifest.db is then not encrypted
}

// ReadKeyMaterial reads the BackupKeyBag and ManifestKey of a Manifest.plist. Every error but a refused budget is
// ErrNoKeys with a reason.
func ReadKeyMaterial(plistBytes []byte, b plist.Budget) (KeyMaterial, error) {
	if len(plistBytes) > MaxManifestPlistBytes {
		return KeyMaterial{}, fmt.Errorf("%w: it is too large (%d bytes, limit %d)", ErrNoKeys, len(plistBytes), MaxManifestPlistBytes)
	}
	v, err := plist.Decode(plistBytes, b)
	if errors.Is(err, plist.ErrNoBudget) {
		return KeyMaterial{}, err
	}
	if err != nil {
		return KeyMaterial{}, fmt.Errorf("%w: it is unreadable: %s", ErrNoKeys, sentinelText(err))
	}
	m, ok := v.(map[string]any)
	if !ok {
		return KeyMaterial{}, fmt.Errorf("%w: it is not a dictionary", ErrNoKeys)
	}
	bag, ok := m["BackupKeyBag"].([]byte)
	if !ok {
		return KeyMaterial{}, fmt.Errorf("%w: it has no BackupKeyBag, or one that is no data", ErrNoKeys)
	}
	out := KeyMaterial{KeyBag: bag}
	if raw, has := m["ManifestKey"]; has {
		if out.ManifestKey, ok = raw.([]byte); !ok {
			return KeyMaterial{}, fmt.Errorf("%w: its ManifestKey is no data", ErrNoKeys)
		}
	}
	return out, nil
}

// Crypt is what the file record of a Files row says about the encryption of the file.
type Crypt struct {
	WrappedKey []byte // the protection class and the wrapped key, nil when there is none
	Reason     string // why there is no key
	Size       int64  // the size the record states, when HasSize
	HasSize    bool
}

// Crypt answers for a wanted regular file that is listed once, after a read with Options.Keys.
func (f *Files) Crypt(fileID string) (Crypt, bool) {
	k, ok := f.kept[fileID]
	if !ok || k.seen != 1 || k.crypt.WrappedKey == nil && k.crypt.Reason == "" {
		return Crypt{}, false
	}
	return k.crypt, true
}

// readCrypt reads the file record, an archived object of the class MBFile. Only a refused budget is an error.
func readCrypt(r sqlitedb.Row, col int, damaged bool, b sqlitedb.Budget) (Crypt, error) {
	blob, ok := r.Blob(col)
	switch {
	case damaged:
		return Crypt{Reason: "the Files row is damaged"}, nil
	case r.IsNull(col):
		return Crypt{Reason: "the Files row has no file record"}, nil
	case !ok:
		return Crypt{Reason: "the file record is not readable as data"}, nil
	case len(blob) > maxFileRecord:
		return Crypt{Reason: "the file record is too large"}, nil
	}
	var c Crypt
	state := keyed.Read(blob, b, func(a *keyed.Archive, root any) bool {
		o, ok := a.Object(root, "MBFile")
		if !ok {
			return false
		}
		c.WrappedKey = slices.Clone(a.Data(o.F["EncryptionKey"]))
		c.Size, c.HasSize = a.Num(o.F["Size"])
		return true
	})
	switch {
	case state == keyed.StateBudget:
		return Crypt{}, plist.ErrNoBudget
	case state == keyed.StateDamaged && len(c.WrappedKey) > 0: // the key carries a check value of its own
	case state != "":
		return Crypt{Reason: "the file record is unreadable (" + state + ")"}, nil
	case len(c.WrappedKey) == 0:
		c.WrappedKey, c.Reason = nil, "the file record holds no key"
	}
	return c, nil
}
