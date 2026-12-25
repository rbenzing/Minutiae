package androidgallery

import (
	"strings"

	"github.com/rbenzing/minutiae/internal/parse"
)

// The packages of the media provider: the legacy one up to Android 10, which stays installed after an upgrade, and the module
// that replaced it, under its AOSP name and the name expected of Google's builds (not confirmed on a device).
const (
	pkgLegacy = "com.android.providers.media"
	pkgModule = "com.android.providers.media.module"
	pkgGoogle = "com.google.android.providers.media.module"
)

func packages() []string { return []string{pkgLegacy, pkgModule, pkgGoogle} }

// place is what the path of a store says: its package and Android user, "" when unknown.
type place struct{ pkg, user string }

// placeOf reads .../<package>/databases/external*.db. The user is named by /data/data (0) and by /data/user/<n>.
func placeOf(logical string) place {
	el := strings.Split(strings.TrimPrefix(logical, "android:"), "/")
	n := len(el)
	if n < 3 || el[n-2] != "databases" || !strings.HasPrefix(el[n-1], "external") {
		return place{}
	}
	for _, pkg := range packages() {
		if el[n-3] != pkg {
			continue
		}
		p := place{pkg: pkg}
		switch {
		case n >= 5 && (el[n-5] == "user" || el[n-5] == "user_de") && isNumber(el[n-4]):
			p.user = el[n-4]
		case n >= 4 && el[n-4] == "data":
			p.user = "0"
		}
		return p
	}
	return place{}
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// sameSource reports whether a comes from the same device, acquisition, partition and snapshot as the database db: identity from
// structure, never from a path alone. An unknown device or acquisition is never the same.
func sameSource(a, db parse.Artifact) bool {
	if a.Source.DeviceID == "" || a.Source.DeviceID != db.Source.DeviceID ||
		a.Acquisition == "" || a.Acquisition != db.Acquisition || a.Source.Partition != db.Source.Partition {
		return false
	}
	x, y := a.Source.Snapshot, db.Source.Snapshot
	return (x == nil) == (y == nil) && (x == nil || *x == *y)
}

// env is what one Parse knows of the case, and its counts. A recovered row has none.
type env struct {
	in              *parse.Input
	place           place
	stale           bool // a store of the provider's successor is beside this one
	elsewhere       bool // the case holds one of this device and user, from another acquisition, partition or snapshot
	oneUser         bool // no store of another Android user, or of an unknown one, is in the case for this device
	notMedia, files map[string]int64
}

func newEnv(in *parse.Input) *env {
	e := &env{in: in, place: placeOf(in.Primary.Logical), notMedia: map[string]int64{}, files: map[string]int64{}}
	if in.Lookup == nil || e.place.user == "" {
		return e
	}
	e.oneUser = true
	for _, pkg := range packages() {
		for _, a := range in.Lookup.Find("android:**/" + pkg + "/databases/external*.db") {
			if a.Source.DeviceID != in.Primary.Source.DeviceID || a.Recovery != nil {
				continue
			}
			p := placeOf(a.Logical)
			e.oneUser = e.oneUser && p.user == e.place.user
			if e.place.pkg == pkgLegacy && p.pkg != pkgLegacy && p.user == e.place.user {
				if sameSource(a, in.Primary) {
					e.stale = true
				} else if a.Source.DeviceID != "" {
					e.elsewhere = true
				}
			}
		}
	}
	return e
}

// successorElsewhere is raw.store_state of a row of the old store when only another source of the device holds the newer store:
// the row may be an old copy, which is not decided.
const successorElsewhere = "successor-from-another-source"

// storeNote says what the old provider's store is worth, "" for any other store.
func (e *env) storeNote() string {
	switch {
	case e.place.pkg != pkgLegacy:
		return ""
	case e.stale:
		return "a stale copy: the case holds the store of the provider that replaced this one"
	case e.elsewhere:
		return "the store of the provider that Android 11 replaced; the case holds the newer store from another source, so these rows may be old copies"
	case e.place.user == "" || e.in.Lookup == nil:
		return "the store of the provider that Android 11 replaced; its Android user is not known, so a newer store was not looked for"
	}
	return "the store of the provider that Android 11 replaced; no newer store of this Android user is in the case"
}

// States of the lookup of a photo's file (raw.file_state).
const (
	fileLinked        = "linked"
	fileMissing       = "missing"        // the case holds no file at the path
	fileOtherSource   = "other-source"   // only from another device, acquisition, partition or snapshot
	fileAmbiguous     = "ambiguous"      // several files at the path
	fileUserUndecided = "user-undecided" // only at an alias of the storage, which may be another Android user's
	fileNotSearchable = "not-searchable" // the stored path cannot be searched for exactly
	fileNoPath        = "no-path"
	fileRecovered     = "not-joined-recovered"
)

// sharedForms are the paths the shared storage of a user is known under; the aliases name no user.
func sharedForms(path string) (named, aliases []string) {
	rest, ok := strings.CutPrefix(path, "/storage/emulated/")
	user, rest, more := strings.Cut(rest, "/")
	if !ok || !more || !isNumber(user) {
		return []string{path}, nil
	}
	tail := user + "/" + rest
	return []string{path, "/data/media/" + tail, "/media/" + tail}, []string{"/sdcard/" + rest, "/storage/self/primary/" + rest}
}

// exact reports whether a path can be looked up as itself: absolute, whole, and without what a glob reads as a pattern.
func exact(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "*\\\x00\uFFFD") {
		return false
	}
	for _, e := range strings.Split(path[1:], "/") {
		if e == "" || e == "." || e == ".." {
			return false
		}
	}
	_, err := parse.CompileGlob("android:" + path)
	return err == nil
}

// file looks up the file of a photo. An alias counts only when the case knows a single Android user and it is the path's.
func (e *env) file(path string) (*parse.Artifact, string) {
	if path == "" {
		return nil, fileNoPath
	}
	if e.in.Lookup == nil || !exact(path) {
		return nil, fileNotSearchable
	}
	named, aliases := sharedForms(path)
	aliasOK := e.oneUser && strings.HasPrefix(path, "/storage/emulated/"+e.place.user+"/")
	var found, same, undecided int
	var hit parse.Artifact
	for i, p := range append(named, aliases...) {
		for _, a := range e.in.Lookup.Find("android:" + p) {
			if a.Logical != "android:"+p {
				continue
			}
			found++
			switch {
			case !sameSource(a, e.in.Primary):
			case i >= len(named) && !aliasOK:
				undecided++
			default:
				same++
				hit = a
			}
		}
	}
	switch {
	case same == 1:
		return &hit, fileLinked
	case same > 1:
		return nil, fileAmbiguous
	case undecided > 0:
		return nil, fileUserUndecided
	case found > 0:
		return nil, fileOtherSource
	}
	return nil, fileMissing
}
