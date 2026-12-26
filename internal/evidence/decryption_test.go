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
		return &Decryption{Scheme: "sqlcipher", Profile: "p", Role: role, Database: "db", PageSize: 4096, Pages: 2}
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
