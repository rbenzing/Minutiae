package artparse

import (
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
)

// namingID is the id of the record that gives a decrypted copy its logical path: for a file of an iOS backup its own
// encrypted original, for an SQLCipher copy the encrypted database, and "" for anything else, such as the list of
// keychain items, which this tool wrote and no device held.
func namingID(m evidence.ManifestRecord) string {
	d := m.Source.Derived
	if m.Source.Kind != evidence.KindDecrypt || d == nil || d.Decryption == nil {
		return ""
	}
	switch d.Decryption.Scheme {
	case evidence.SchemeIOSBackup:
		return d.ParentID
	case evidence.SchemeIOSKeychain:
		return ""
	}
	return d.Decryption.Database
}

// copyOf is the id of the decrypted copy that stands for an encrypted backup file, or "". Every run of the decryption
// writes copies of its own; whole copies of one file are equal, so the first whole one stands for it, and without one the
// first.
func (s *Snapshot) copyOf(id string) string {
	s.copiesOnce.Do(func() {
		s.copies = map[string]string{}
		whole := map[string]bool{}
		for _, m := range s.records {
			if !evidence.IsDecryptedBackupFile(m) {
				continue
			}
			p := m.Source.Derived.ParentID
			if _, has := s.copies[p]; !has || !whole[p] && !m.Incomplete {
				s.copies[p], whole[p] = m.ID, !m.Incomplete
			}
		}
	})
	return s.copies[id]
}

// readAsCopy says that another decrypted copy stands for m: m is an encrypted backup file that has one, or a repeated copy.
func (s *Snapshot) readAsCopy(m evidence.ManifestRecord) bool {
	if evidence.IsDecryptedBackupFile(m) {
		return s.copyOf(m.Source.Derived.ParentID) != m.ID
	}
	return m.Source.Kind == "backup" && s.copyOf(m.ID) != ""
}

// acquisitionOf is the acquisition a member belongs to: a decrypted backup file belongs to that of its backup, so files that
// different runs decrypted are found from each other.
func (m Member) acquisitionOf() string {
	if m.original != nil {
		return acquisitionOf(*m.original)
	}
	return acquisitionOf(m.Artifact)
}

// sourceInfo is what a parser sees as the source of a member: a decrypted backup file is the file of the backup it stands
// for, so that a parser tells the backups of one acquisition apart by their directory.
func (m Member) sourceInfo() parse.SourceInfo {
	si := SourceInfo(m.Artifact)
	if m.original != nil {
		si.Kind, si.RemotePath = m.original.Source.Kind, m.original.Source.RemotePath
	}
	return si
}

// decryptedManifest is the decrypted copy of the Manifest.db id, nil when there is none. Copies that differ cannot both be
// its content: why then says so, and nothing is named.
func decryptedManifest(s *Snapshot, id string) (rec *evidence.ManifestRecord, why string) {
	for i := range s.records {
		m := &s.records[i]
		d := m.Source.Derived
		if m.Source.Kind != evidence.KindDecrypt || m.Incomplete || d == nil || d.Decryption == nil ||
			d.Decryption.Scheme != evidence.SchemeIOSBackup || d.Decryption.Role != evidence.DecryptedManifest || d.ParentID != id {
			continue
		}
		if rec != nil && rec.SHA256 != m.SHA256 {
			return nil, "ambiguous: the decrypted copies of Manifest.db differ"
		}
		if rec == nil {
			rec = m
		}
	}
	return rec, ""
}
