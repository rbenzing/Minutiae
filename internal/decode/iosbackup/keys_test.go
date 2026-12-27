package iosbackup_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/iosbackup"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/sqlitefile/sqlitetest"
)

func encryptedBackup(t *testing.T) map[string][]byte {
	t.Helper()
	z, err := zip.OpenReader("../backupcrypt/testdata/backup.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	out := map[string][]byte{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if out[f.Name], err = io.ReadAll(r); err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
	}
	return out
}

func TestReadKeyMaterial(t *testing.T) {
	m, err := iosbackup.ReadKeyMaterial(encryptedBackup(t)["Manifest.plist"], budget())
	if err != nil || !bytes.HasPrefix(m.KeyBag, []byte("VERS")) || len(m.ManifestKey) != 44 {
		t.Fatalf("key bag of %d bytes, manifest key of %d, %v", len(m.KeyBag), len(m.ManifestKey), err)
	}
	for name, doc := range map[string][]byte{
		"not a plist": []byte("nothing"), "no dictionary": []byte(xmlHead + "<array/></plist>"), "no bag": xmlDict(`<key>ManifestKey</key><data>AAAA</data>`),
		"bag is text": xmlDict(`<key>BackupKeyBag</key><string>x</string>`),
		"key is text": xmlDict(`<key>BackupKeyBag</key><data>AAAA</data><key>ManifestKey</key><string>x</string>`),
		"over size":   bytes.Repeat([]byte(" "), iosbackup.MaxManifestPlistBytes+1),
	} {
		if _, err := iosbackup.ReadKeyMaterial(doc, budget()); !errors.Is(err, iosbackup.ErrNoKeys) {
			t.Errorf("%s: %v, want ErrNoKeys", name, err)
		}
	}
	// a backup of iOS 10.0 has a bag and a plain Manifest.db
	if m, err := iosbackup.ReadKeyMaterial(xmlDict(`<key>BackupKeyBag</key><data>AAAA</data>`), budget()); err != nil || m.ManifestKey != nil {
		t.Errorf("no ManifestKey: %v, %v", m, err)
	}
}

func TestFilesCryptStatesWhyAFileHasNoKey(t *testing.T) {
	row := frow{id: fid(1), domain: "HomeDomain", rel: "a", flags: int64(1)}
	b := manifestBuilder(filesDDL, row)
	bud := parse.NewBudget(1 << 30)
	f, err := iosbackup.ReadFiles(context.Background(), filesOf(b.Bytes()), bud.View(), wantIDs(fid(1)), iosbackup.Options{Keys: true})
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := f.Crypt(fid(1)); !ok || c.WrappedKey != nil || c.Reason != "the Files row has no file record" {
		t.Errorf("NULL record: %+v %v", c, ok)
	}
	if _, ok := f.Crypt(fid(2)); ok {
		t.Error("a file that is not listed has a key")
	}
	if f, err = iosbackup.ReadFiles(context.Background(), filesOf(b.Bytes()), bud.View(), wantIDs(fid(1)), iosbackup.Options{}); err != nil {
		t.Fatal(err)
	} else if c, ok := f.Crypt(fid(1)); ok {
		t.Errorf("not asked for keys, got %+v", c)
	}
	noFile := strings.Replace(filesDDL, ", file BLOB", ", other BLOB", 1)
	var ue *sqlitedb.UnsupportedSchemaError
	if _, err := iosbackup.ReadFiles(context.Background(), filesOf(manifestBuilder(noFile, row).Bytes()), bud.View(), wantIDs(fid(1)), iosbackup.Options{Keys: true}); !errors.As(err, &ue) {
		t.Errorf("no file column: %v", err)
	}
}

// One huge file record is a file without a key; the other files of the backup keep theirs.
func TestFilesCryptRefusesAHugeRecordAlone(t *testing.T) {
	huge := []byte(xmlHead + "<array>" + strings.Repeat("<true/>", 600_000) + "</array></plist>")
	b := sqlitetest.New(sqlitetest.Options{})
	tb := b.CreateTable("Files", filesDDL)
	tb.Insert(1, fid(1), "HomeDomain", "a", int64(1), huge)
	tb.Insert(2, fid(2), "HomeDomain", "b", int64(1), nil)
	f, err := iosbackup.ReadFiles(context.Background(), filesOf(b.Bytes()), budget(), wantIDs(fid(1), fid(2)), iosbackup.Options{Keys: true})
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := f.Crypt(fid(1)); !ok || c.WrappedKey != nil || !strings.Contains(c.Reason, "too large") {
		t.Errorf("the huge record: %+v %v", c, ok)
	}
	if _, ok := f.Crypt(fid(2)); !ok {
		t.Error("the row after it is lost")
	}
}
