package iostelegram

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/plist"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

// The app label (plan P11, rulings B3, PL2, Q10) comes from structure only, in the 4I2 vocabulary: the backup domain
// names the app; at an app group the container metadata plist, found with one in.Lookup.Find at the exact path
// built from the primary's own path and taken only from the primary's own source, names it through
// MCMMetadataIdentifier (a key from memory, as in 4I2). Nothing in the store labels the app, and the label never
// gates applicability: Probe never reads it.

const (
	maxContainerMeta = 64 << 10 // the most bytes of the metadata plist that are read
	metaKey          = "MCMMetadataIdentifier"
	maxIdentifier    = 256
	sourceBackup     = "backup"
)

// The values of the label (the 4I2 vocabulary).
const (
	appTelegram     = "telegram"
	appUnknown      = "unknown"
	basisDomain     = "backup_domain"
	basisMetadata   = "container_metadata"
	stateNoMeta     = "no-container-metadata"
	stateOtherID    = "metadata-other-identifier"
	stateUnreadable = "metadata-unreadable"
	stateNoID       = "metadata-no-identifier"
	metaMissing     = "missing"
	metaOtherSource = "other-source"
	metaAmbiguous   = "ambiguous"
	metaRefused     = "lookup-refused"
)

// appLabel is the app of a store and how that was decided. App is "telegram" or "unknown" (empty away from the app
// path: no label is stated there); Basis is set only for telegram; State only for unknown. Identifier is the cleaned
// stored identifier of a metadata-other-identifier, MetaError why no usable metadata file was found (missing,
// other-source, ambiguous, lookup-refused) or the kind of an unreadable one.
type appLabel struct{ App, Basis, State, Identifier, MetaError string }

// labelOf labels the store at place p (Parse only). At the domain the label is the domain's and nothing is looked up;
// at an app group one Find is made for <container>/<metaName>, and only an artifact whose logical path is exactly that
// path and whose source is the primary's counts; away from the app path there is no label. A read that fails is an
// error (an I/O fact is no label), never an unknown app.
func labelOf(in *parse.Input, p dbPlace) (appLabel, error) {
	switch p.Place {
	case placeDomain:
		return appLabel{App: appTelegram, Basis: basisDomain}, nil
	case placeOther:
		return appLabel{}, nil
	}
	unknown := func(state, kind string) (appLabel, error) {
		return appLabel{App: appUnknown, State: state, MetaError: kind}, nil
	}
	want := p.Container + "/" + metaName
	if in.Lookup == nil {
		return appLabel{}, errors.New(Name + ": no case lookup")
	}
	if _, err := parse.CompileGlob(want); err != nil {
		return unknown(stateNoMeta, metaRefused) // the container's own name is no glob: no Find is made
	}
	var found, same []parse.Artifact
	for _, a := range in.Lookup.Find(want) {
		if a.Logical != want {
			continue
		}
		found = append(found, a)
		if sameSource(a, in.Primary) {
			same = append(same, a)
		}
	}
	switch {
	case len(found) == 0:
		return unknown(stateNoMeta, metaMissing)
	case len(same) == 0:
		return unknown(stateNoMeta, metaOtherSource)
	case len(same) > 1:
		return unknown(stateNoMeta, metaAmbiguous)
	}
	a := same[0]
	if a.Size > maxContainerMeta {
		return unknown(stateUnreadable, "too-large")
	}
	r, err := in.Lookup.Open(a)
	if err != nil {
		return appLabel{}, fmt.Errorf("%s: opening the container metadata: %w", Name, err)
	}
	// the host's size is what the manifest recorded: read one byte more, so a longer file is still too large
	buf, err := io.ReadAll(io.NewSectionReader(r, 0, maxContainerMeta+1))
	if err != nil {
		return appLabel{}, fmt.Errorf("%s: reading the container metadata: %w", Name, err)
	}
	if len(buf) > maxContainerMeta {
		return unknown(stateUnreadable, "too-large")
	}
	m := &meter{b: in.Budget}
	defer m.release()
	v, err := plist.Decode(buf, m)
	if err != nil {
		kind := "undecodable"
		if errors.Is(err, plist.ErrNoBudget) {
			kind = "budget" // a fact about this run, not about the data
		}
		return unknown(stateUnreadable, kind)
	}
	dict, ok := v.(map[string]any)
	if !ok {
		return unknown(stateUnreadable, "not-a-dictionary")
	}
	id, ok := dict[metaKey].(string)
	if !ok {
		return unknown(stateNoID, "")
	}
	if id == metaIDTelegram {
		return appLabel{App: appTelegram, Basis: basisMetadata}, nil
	}
	l := appLabel{App: appUnknown, State: stateOtherID}
	l.Identifier = common.CleanText([]byte(id), maxIdentifier).Text
	return l, nil
}

// labelKeys are the note and raw keys of the label, in note order.
func labelKeys() []string {
	return []string{"app", "app_basis", "app_state", "container_meta_error", "container_identifier"}
}

// note writes the label as job notes (before rowrun.Run: the first write of a key wins). No label writes nothing.
func (l appLabel) note(out parse.Emitter) {
	raw := map[string]any{}
	l.raw(raw)
	for _, k := range labelKeys() {
		if s, ok := raw[k].(string); ok {
			out.Note(k, s)
		}
	}
}

// raw states the label in a record's raw object: the same keys as the notes, an absent one absent.
func (l appLabel) raw(raw map[string]any) {
	if l.App == "" {
		return
	}
	raw["app"] = l.App
	if l.Basis != "" {
		raw["app_basis"] = l.Basis
	}
	if l.State != "" {
		raw["app_state"] = l.State
	}
	if l.MetaError != "" {
		raw["container_meta_error"] = l.MetaError
	}
	if l.State == stateOtherID {
		raw["container_identifier"] = l.Identifier
	}
}

// backupDir is the first element of the remote path of a backup artifact: the directory of the backup.
func backupDir(a parse.Artifact) string {
	d, _, _ := strings.Cut(a.Source.RemotePath, "/")
	return d
}

// sameSource reports whether artifact a comes from the same device, acquisition, partition and snapshot as the store
// db (restated from ioswhatsapp: identity from structure, never from a path match alone). Device and acquisition must
// be present on both sides; when either artifact is a backup file, both must be, from the same backup directory.
func sameSource(a, db parse.Artifact) bool {
	if a.Source.DeviceID == "" || a.Source.DeviceID != db.Source.DeviceID {
		return false
	}
	if a.Acquisition == "" || a.Acquisition != db.Acquisition || a.Source.Partition != db.Source.Partition {
		return false
	}
	x, y := a.Source.Snapshot, db.Source.Snapshot
	if (x == nil) != (y == nil) || (x != nil && *x != *y) {
		return false
	}
	if a.Source.Kind == sourceBackup || db.Source.Kind == sourceBackup {
		if a.Source.Kind != sourceBackup || db.Source.Kind != sourceBackup {
			return false
		}
		if d := backupDir(db); d == "" || d != backupDir(a) {
			return false
		}
	}
	return true
}
