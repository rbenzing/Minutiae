package hostdriver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func systemFile(name string) string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32", name)
}

// Both files come with every Windows; the second carries no signature itself and is listed in a catalog.
func TestFileOfWindowsIsValidAndNamesItsSigner(t *testing.T) {
	for _, tc := range []struct{ name, by string }{{`drivers\usbser.sys`, ""}, {"where.exe", "catalog"}} {
		p := systemFile(tc.name)
		f, err := System{}.File(p)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(b); f.SHA256 != hex.EncodeToString(sum[:]) || f.Size != int64(len(b)) {
			t.Errorf("%s: hash or size is not that of the file: %+v", tc.name, f)
		}
		if f.Signature.Status != Valid || !strings.HasPrefix(f.Signature.Signer, "Microsoft") || (tc.by != "" && f.Signature.By != tc.by) {
			t.Errorf("%s: signature = %+v", tc.name, f.Signature)
		}
	}
}

// embeddedSigned finds a program of this Windows that carries its signature inside.
func embeddedSigned(t *testing.T) []byte {
	t.Helper()
	for _, n := range []string{`drivers\usbser.sys`, `drivers\winusb.sys`, "ntoskrnl.exe", "ntdll.dll", "kernel32.dll"} {
		if f, err := (System{}).File(systemFile(n)); err == nil && f.Signature.Status == Valid && f.Signature.By == "file" {
			b, err := os.ReadFile(systemFile(n))
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
	}
	t.Skip("no Windows program with a signature inside")
	return nil
}

func TestChangedFileIsNeverValid(t *testing.T) {
	good := embeddedSigned(t)
	dir := t.TempDir()
	check := func(name string, b []byte) Signature {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := System{}.File(p)
		if err != nil {
			t.Fatal(err)
		}
		return f.Signature
	}
	if s := check("same.sys", good); s.Status != Valid {
		t.Errorf("an exact copy: %+v", s)
	}
	bad := bytes.Clone(good)
	bad[len(bad)/2]++
	if s := check("changed.sys", bad); s.Status != Invalid || s.Detail == "" {
		t.Errorf("one changed byte: %+v, want invalid", s)
	}
	if s := check("ü text.sys", []byte("no driver")); s.Status != None {
		t.Errorf("a text file: %+v, want none", s)
	}
	if s := check("empty.sys", nil); s.Status == Valid {
		t.Errorf("an empty file: %+v", s)
	}
}

func TestFileThatCannotBeReadIsAnError(t *testing.T) {
	if f, err := (System{}).File(filepath.Join(t.TempDir(), "gone.sys")); err == nil {
		t.Errorf("a missing file gave %+v", f)
	}
	if f, err := (System{}).File(t.TempDir()); err == nil {
		t.Errorf("a folder gave %+v", f)
	}
}

// What is attached differs from computer to computer: the list is read, and what it says is consistent.
func TestDevicesOfThisComputer(t *testing.T) {
	ds, err := System{}.Devices()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if d.Instance == "" || (d.File == nil && len(d.Problems) == 0) {
			t.Errorf("%+v: a driver that is not known has no reason", d)
		}
	}
}

func TestDriverOfReadsAServiceOfThisComputer(t *testing.T) {
	var d Driver
	d.Service = "usbser"
	(System{}).readService(&d)
	if d.File == nil || d.File.Signature.Status != Valid || !strings.HasSuffix(strings.ToLower(d.File.Path), "usbser.sys") {
		t.Errorf("driver = %+v", d)
	}
	d = Driver{Service: "minutiae-no-such-service"}
	(System{}).readService(&d)
	if d.File != nil || len(d.Problems) == 0 {
		t.Errorf("an unknown service = %+v", d)
	}
}
