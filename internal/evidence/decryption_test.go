package evidence

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func decryptRecs() []ManifestRecord {
	note := func(role string) *Decryption {
		return &Decryption{Scheme: SchemeSQLCipher, Profile: "p", Role: role, Database: "db", PageSize: 4096, Pages: 2}
	}
	rec := func(id string, size int64) ManifestRecord {
		return ManifestRecord{ID: id, Path: "artifacts/d/a/" + id, SHA256: "sha-" + id, Size: size, Source: Source{Kind: "file"}}
	}
	db, wal, ddb, dwal := rec("db", 8192), rec("wal", 8272), rec("ddb", 8192), rec("dwal", 8272)
	ddb.Source = Source{Kind: KindDecrypt, Derived: &Derivation{ParentID: "db", ParentSHA256: "sha-db", Decryption: note(DecryptedDatabase)}}
	dwal.Source = Source{Kind: KindDecrypt, Derived: &Derivation{ParentID: "wal", ParentSHA256: "sha-wal", Decryption: note(DecryptedLog)}}
	return []ManifestRecord{db, wal, ddb, dwal}
}

func TestVerifyChecksDecryptedArtifacts(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(r []ManifestRecord)
		want   string
	}{
		"sound":          {func([]ManifestRecord) {}, ""},
		"no description": {func(r []ManifestRecord) { r[2].Source.Derived.Decryption = nil }, "without a decryption description"},
		"no derivation":  {func(r []ManifestRecord) { r[2].Source.Derived = nil }, "without a decryption description"},
		"another kind":   {func(r []ManifestRecord) { r[2].Source.Kind = "file" }, `of kind "file"`},
		"size":           {func(r []ManifestRecord) { r[2].Size = 4096 }, "holds 4096 bytes"},
		"larger":         {func(r []ManifestRecord) { r[2].Size, r[2].Incomplete = 8193, true }, "holds 8193 bytes"},
		"failed, complete": {func(r []ManifestRecord) {
			d := r[2].Source.Derived.Decryption
			d.FailedPages, d.FailedRanges = 1, []PageRange{{2, 1}}
		}, "not flagged incomplete"},
		"failed, incomplete": {func(r []ManifestRecord) {
			d := r[2].Source.Derived.Decryption
			d.FailedPages, d.FailedRanges, r[2].Incomplete = 1, []PageRange{{2, 1}}, true
		}, ""},
		"failed, not listed": {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.FailedPages, r[2].Incomplete = 1, true }, "lists 0 failed pages but counts 1"},
		"range":              {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.FailedRanges = []PageRange{{0, 1}} }, "impossible range"},
		"counts":             {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.ZeroPages = 3 }, "impossible page counts"},
		"pages":              {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.Pages = 1 }, "counts 1 pages and 0 further bytes"},
		"frames":             {func(r []ManifestRecord) { r[3].Source.Derived.Decryption.Pages = 3 }, "counts 3 pages and 0 further bytes"},
		"tail":               {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.TailBytes = 5 }, "2 pages and 5 further bytes"},
		"page size":          {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.PageSize = 0 }, "impossible page size"},
		"empty log":          {func(r []ManifestRecord) { r[1].Size, r[3].Size, r[3].Source.Derived.Decryption.Pages = 0, 0, 0 }, ""},
		"parent incomplete":  {func(r []ManifestRecord) { r[0].Incomplete, r[2].Source.Derived.ParentIncomplete = true, true }, "original is incomplete"},
		"parent, both flagged": {func(r []ManifestRecord) {
			r[0].Incomplete, r[2].Incomplete, r[2].Source.Derived.ParentIncomplete = true, true, true
		}, ""},
		"parent flag":     {func(r []ManifestRecord) { r[2].Source.Derived.ParentIncomplete = true }, "records its original as incomplete"},
		"role":            {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.Role = "x" }, `unknown role "x"`},
		"database":        {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.Database = "wal" }, `names database "wal"`},
		"log's database":  {func(r []ManifestRecord) { r[3].Source.Derived.Decryption.Database = "gone" }, `names database "gone"`},
		"twice decrypted": {func(r []ManifestRecord) { r[0].Source.Kind = KindDecrypt }, "itself decrypted"},
	} {
		recs := decryptRecs()
		tc.change(recs)
		var rep VerifyReport
		checkDecryptions(&rep, recs)
		switch got := strings.Join(rep.Problems, "\n"); {
		case tc.want == "" && got != "":
			t.Errorf("%s: %s", name, got)
		case !strings.Contains(got, tc.want):
			t.Errorf("%s: %q lacks %q", name, got, tc.want)
		}
		if name == "sound" && !slices.ContainsFunc(rep.Notices, func(s string) bool { return strings.Contains(s, "not repeated") }) {
			t.Errorf("verify does not say that the decryption is not repeated: %q", rep.Notices)
		}
	}
}

func backupRecs() []ManifestRecord {
	rec := func(id, parent string, size int64, x *Decryption) ManifestRecord {
		r := ManifestRecord{ID: id, Path: "artifacts/d/a/" + id, SHA256: "sha-" + id, Size: size, Source: Source{Kind: "backup", RemotePath: "U/" + id}}
		if id == "db" {
			r.Source.RemotePath = "U/Manifest.db"
		}
		if x != nil {
			x.Scheme, x.Database = SchemeIOSBackup, "db"
			r.Source = Source{Kind: KindDecrypt, Derived: &Derivation{ParentID: parent, ParentSHA256: "sha-" + parent, Decryption: x}}
		}
		return r
	}
	return []ManifestRecord{
		rec("db", "", 8208, nil), rec("f", "", 32, nil), rec("ddb", "db", 8192, &Decryption{Role: DecryptedManifest, Padding: "valid"}),
		rec("df", "f", 20, &Decryption{Role: DecryptedFile, Padding: "valid"}),
	}
}

func TestVerifyChecksDecryptedBackupFiles(t *testing.T) {
	x := func(r []ManifestRecord) *Decryption { return r[3].Source.Derived.Decryption }
	for name, tc := range map[string]struct {
		change func(r []ManifestRecord)
		want   string
	}{
		"sound":                {func([]ManifestRecord) {}, ""},
		"too short":            {func(r []ManifestRecord) { r[3].Size = 15 }, "holds 15 bytes"},
		"no padding removed":   {func(r []ManifestRecord) { r[3].Size = 32 }, "holds 32 bytes"},
		"bad padding, whole":   {func(r []ManifestRecord) { x(r).Padding, r[3].Size = "invalid", 32 }, "not flagged incomplete"},
		"bad padding":          {func(r []ManifestRecord) { x(r).Padding, r[3].Size, r[3].Incomplete = "invalid", 32, true }, ""},
		"larger":               {func(r []ManifestRecord) { x(r).Padding, r[3].Size, r[3].Incomplete = "invalid", 33, true }, "holds 33 bytes"},
		"stopped":              {func(r []ManifestRecord) { x(r).Padding, r[3].Size, r[3].Incomplete = "", 16, true }, ""},
		"stopped, whole":       {func(r []ManifestRecord) { x(r).Padding = "" }, "not flagged incomplete"},
		"empty":                {func(r []ManifestRecord) { x(r).Padding, r[1].Size, r[3].Size = "empty", 0, 0 }, ""},
		"empty of a full file": {func(r []ManifestRecord) { x(r).Padding, r[3].Size = "empty", 0 }, "holds 0 bytes"},
		"padding word":         {func(r []ManifestRecord) { x(r).Padding = "x" }, `unknown padding state "x"`},
		"role":                 {func(r []ManifestRecord) { x(r).Role = DecryptedDatabase }, "unknown role"},
		"scheme":               {func(r []ManifestRecord) { x(r).Scheme = "x" }, `unknown scheme "x"`},
		"manifest gone":        {func(r []ManifestRecord) { x(r).Database = "gone" }, `names Manifest.db "gone"`},
		"not a manifest":       {func(r []ManifestRecord) { r[0].Source.RemotePath = "U/ab/photo" }, "is not the Manifest.db of its backup"},
		"other backup":         {func(r []ManifestRecord) { r[0].Source.RemotePath = "V/Manifest.db" }, "is not the Manifest.db of its backup"},
		"other acquisition":    {func(r []ManifestRecord) { r[0].Path = "artifacts/d/b/db" }, "is not the Manifest.db of its backup"},
		"manifest is itself":   {func(r []ManifestRecord) { x(r).Database = "f" }, `names Manifest.db "f"`},
		"of another manifest":  {func(r []ManifestRecord) { r[2].Source.Derived.Decryption.Database = "f" }, `names Manifest.db "f"`},
		"parent incomplete":    {func(r []ManifestRecord) { r[1].Incomplete, r[3].Source.Derived.ParentIncomplete = true, true }, "original is incomplete"},
		"twice decrypted":      {func(r []ManifestRecord) { r[1].Source.Kind = KindDecrypt }, "itself decrypted"},
	} {
		recs := backupRecs()
		tc.change(recs)
		var rep VerifyReport
		checkDecryptions(&rep, recs)
		switch got := strings.Join(rep.Problems, "\n"); {
		case tc.want == "" && got != "":
			t.Errorf("%s: %s", name, got)
		case !strings.Contains(got, tc.want):
			t.Errorf("%s: %q lacks %q", name, got, tc.want)
		}
	}
}

// keychainRecs is a keychain list (4) beside the sound backup of backupRecs.
func keychainRecs() []ManifestRecord {
	recs := backupRecs()
	return append(recs, ManifestRecord{ID: "k", Path: "artifacts/d/k/list", Size: 9, Source: Source{Kind: KindDecrypt, Derived: &Derivation{
		ParentID: recs[3].ID, Decryption: &Decryption{Scheme: SchemeIOSKeychain, Profile: SecretsWithheld, Role: DecryptedKeychain, Database: recs[0].ID},
	}}})
}

func TestVerifyChecksKeychainLists(t *testing.T) {
	x := func(r []ManifestRecord) *Decryption { return r[4].Source.Derived.Decryption }
	for name, tc := range map[string]struct {
		change func(r []ManifestRecord)
		want   string
	}{
		"sound":            {func([]ManifestRecord) {}, ""},
		"with secrets":     {func(r []ManifestRecord) { x(r).Profile = SecretsIncluded }, ""},
		"profile":          {func(r []ManifestRecord) { x(r).Profile = "x" }, `unknown profile "x"`},
		"role":             {func(r []ManifestRecord) { x(r).Role = DecryptedFile }, "unknown role"},
		"of the encrypted": {func(r []ManifestRecord) { r[4].Source.Derived.ParentID = r[1].ID }, "is not a decrypted file of a backup"},
		"other manifest":   {func(r []ManifestRecord) { x(r).Database = r[1].ID }, "names Manifest.db"},
		"of a cut copy": {func(r []ManifestRecord) {
			r[3].Incomplete, r[4].Source.Derived.ParentIncomplete = true, true
		}, "original is incomplete"},
	} {
		recs := keychainRecs()
		tc.change(recs)
		var rep VerifyReport
		checkDecryptions(&rep, recs)
		if got := strings.Join(rep.Problems, "\n"); tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestVerifyBoundsDecryptionProblems(t *testing.T) {
	var recs []ManifestRecord
	for i := range 3 * verifyMaxPerKind {
		recs = append(recs, ManifestRecord{ID: fmt.Sprint(i), Source: Source{Kind: KindDecrypt}})
	}
	var rep VerifyReport
	checkDecryptions(&rep, recs)
	if len(rep.Problems) != verifyMaxPerKind+1 {
		t.Errorf("%d problems", len(rep.Problems))
	}
}

func TestDecryptKindNeedsItsDescription(t *testing.T) {
	c := newTestCase(t)
	for _, src := range []Source{{Kind: KindDecrypt}, {Kind: KindDecrypt, Derived: &Derivation{ParentID: "x"}}} {
		if _, err := c.NewArtifact("d", "a", "x", src); !errors.Is(err, ErrDecryptNeedsDecryption) {
			t.Errorf("%+v: %v", src, err)
		}
	}
}
