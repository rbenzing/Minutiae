package gui

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/present"
)

type artifactList struct {
	Text, Count, Prev, Next string
	Artifacts               []artifactLine
}

type artifactLine struct {
	evidence.ManifestRecord
	State string
}

// artifactState is what qualifies a: what the manifest says of it and of the artifacts it was made from. A copy of
// something recovered, or read from a snapshot, is that too. "complete" is an artifact with nothing to say against it.
func artifactState(a evidence.ManifestRecord, byID map[string]evidence.ManifestRecord) string {
	var recovered, snapshot, decrypted, partSource, unread, mayUnread bool
	broken := ""
	for x, seen := a, map[string]bool{a.ID: true}; ; {
		recovered = recovered || evidence.IsRecoveredKind(x.Source.Kind)
		d := x.Source.Derived
		if d == nil {
			break
		}
		recovered = recovered || d.Recovery != nil
		snapshot = snapshot || d.Snapshot != nil
		decrypted = decrypted || d.Decryption != nil
		if g := d.AcquisitionGaps; g != nil {
			unread = unread || x.ID == a.ID && !g.Unknown
			mayUnread = mayUnread || x.ID != a.ID || g.Unknown
		}
		parent, ok := byID[d.ParentID]
		partSource = partSource || d.ParentIncomplete || parent.Incomplete
		if !ok || seen[parent.ID] {
			broken = "source not in the case"
			if ok {
				broken = "sources lead back to itself"
			}
			break
		}
		seen[parent.ID], x = true, parent
	}
	var out []string
	for _, s := range []struct {
		on   bool
		word string
	}{
		{recovered, "recovered"},
		{snapshot, "from a snapshot"},
		{decrypted, "decrypted"},
		{a.Incomplete, "incomplete"},
		{partSource, "source incomplete"},
		{unread, "holds unread bytes"},
		{mayUnread && !unread, "may hold unread bytes"},
		{broken != "", broken},
	} {
		if s.on {
			out = append(out, s.word)
		}
	}
	return cmp.Or(strings.Join(out, ", "), "complete")
}

func index(man []evidence.ManifestRecord) map[string]evidence.ManifestRecord {
	out := make(map[string]evidence.ManifestRecord, len(man))
	for _, a := range man {
		out[a.ID] = a
	}
	return out
}

func (s *Server) artifacts(r *http.Request) (view, error) {
	v := r.URL.Query()
	no := 1
	if p := v.Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			return view{}, failure{http.StatusBadRequest, "The address names no page of the list."}
		}
		no = n
	}
	man, err := s.c.Manifest()
	if err != nil {
		return view{}, err
	}
	byID := index(man)
	d := artifactList{Text: v.Get("q")}
	if want := strings.ToLower(d.Text); want != "" {
		man = slices.DeleteFunc(man, func(a evidence.ManifestRecord) bool {
			return !strings.Contains(strings.ToLower(a.Path+"\n"+a.ID+"\n"+a.SHA256+"\n"+a.MD5+"\n"+a.Source.RemotePath), want)
		})
	}
	d.Count = number(int64(len(man)), "artifact")
	pages := max(1, (len(man)+pageSize-1)/pageSize)
	if no > pages {
		return view{}, failure{http.StatusNotFound, fmt.Sprintf("The list has %d page(s).", pages)}
	}
	f := form{Path: r.URL.Path, values: v}
	if no > 1 {
		d.Prev = f.with("page", strconv.Itoa(no-1))
	}
	if no < pages {
		d.Next = f.with("page", strconv.Itoa(no+1))
	}
	for _, a := range man[(no-1)*pageSize : min(no*pageSize, len(man))] {
		d.Artifacts = append(d.Artifacts, artifactLine{a, artifactState(a, byID)})
	}
	return view{Title: "Artifacts", Name: "artifacts", Data: d}, nil
}

func (s *Server) artifact(r *http.Request) (view, error) {
	id := r.URL.Query().Get("id")
	man, err := s.c.Manifest()
	if err != nil {
		return view{}, err
	}
	is := func(a evidence.ManifestRecord) bool { return a.ID == id }
	i := slices.IndexFunc(man, is)
	if i < 0 {
		return view{}, failure{http.StatusNotFound, "The case holds no artifact with this id."}
	}
	if slices.IndexFunc(man[i+1:], is) >= 0 {
		return view{}, fmt.Errorf("%w: artifact id %q is in the manifest more than once", evidence.ErrIntegrity, id)
	}
	a := man[i]
	parent := ""
	if d := a.Source.Derived; d != nil {
		parent = d.ParentID
	}
	byID := index(man)
	var files []shown
	if x := s.look(r, named{ID: id}, byID); x.Reason != notShown { // most artifacts are no pictures
		files = append(files, x)
	}
	var entry bytes.Buffer
	enc := json.NewEncoder(&entry)
	enc.SetEscapeHTML(false) // the template does
	enc.SetIndent("", "  ")
	if err := enc.Encode(a); err != nil {
		return view{}, err
	}
	return view{Title: "Artifact", Name: "artifact", Data: struct {
		ID, Parent string
		Incomplete bool
		Error      string
		Fields     []present.Field
		Entry      string
		Files      []shown
	}{id, parent, a.Incomplete, cmp.Or(a.Error, "no reason recorded"), append([]present.Field{{Name: "state", Value: artifactState(a, byID)}}, artifactFields(a)...), entry.String(), files}}, nil
}

// artifactFields are the main facts of the manifest on one artifact. The page shows its whole entry below them.
func artifactFields(a evidence.ManifestRecord) []present.Field {
	s := a.Source
	out := []present.Field{
		{Name: "id", Value: a.ID},
		{Name: "path in the case", Value: a.Path},
		{Name: "bytes", Value: present.Count(a.Size)},
		{Name: "sha256", Value: a.SHA256},
		{Name: "md5", Value: a.MD5},
		{Name: "kind", Value: s.Kind},
		{Name: "device", Value: s.DeviceID},
		{Name: "path on the device", Value: s.RemotePath},
		{Name: "changed on the device", Value: s.RemoteMTime},
		{Name: "partition", Value: s.Partition},
		{Name: "imported from", Value: s.OriginalPath},
		{Name: "started", Value: a.Started},
		{Name: "finished", Value: a.Finished},
	}
	if s.Segments > 0 {
		out = append(out, present.Field{Name: "segment", Value: fmt.Sprintf("%d of %d", s.Segment, s.Segments)})
	}
	if d := s.Derived; d != nil {
		out = append(out, present.Field{Name: "made from artifact", Value: d.ParentID}, present.Field{Name: "path in the image", Value: d.FSPath})
		if d.FSType != "" {
			out = append(out, present.Field{Name: "file system", Value: fmt.Sprintf("%s, partition %d", d.FSType, d.Partition)})
		}
		for _, k := range slices.Sorted(maps.Keys(d.Times)) {
			out = append(out, present.Field{Name: "time: " + k, Value: d.Times[k]})
		}
		if x := d.Recovery; x != nil {
			out = append(out, present.Field{Name: "recovered", Value: recoveredText(x)})
		}
		if d.Snapshot != nil {
			out = append(out, present.Field{Name: "snapshot", Value: fmt.Sprintf("read from the snapshot %q (transaction %d), not from the live files", d.Snapshot.Name, d.Snapshot.Xid)})
		}
		if d.Encrypted {
			out = append(out, present.Field{Name: "encrypted", Value: "yes"})
		}
		if d.ParentIncomplete {
			out = append(out, present.Field{Name: "source", Value: "the artifact it was made from is incomplete"})
		}
		if d.AcquisitionGaps != nil {
			out = append(out, present.Field{Name: "gaps", Value: "it holds, or may hold, bytes the acquisition could not read (the manifest has the ranges)"})
		}
		if d.Decryption != nil {
			out = append(out, present.Field{Name: "decrypted", Value: decryptedText(d.Decryption)})
		}
	}
	return slices.DeleteFunc(out, func(f present.Field) bool { return f.Value == "" })
}

func recoveredText(x *evidence.Recovery) string {
	out := x.Class + ", method " + x.Method
	if x.Confidence != nil {
		out += fmt.Sprintf(", confidence %d of 100", *x.Confidence)
	}
	lines := append([]string{out}, x.Basis...)
	for _, a := range x.Assumptions {
		lines = append(lines, "assumed: "+a)
	}
	if j := x.Journal; j != nil {
		t := fmt.Sprintf("journal transaction %d, in the %s part, ", j.Seq, j.Region)
		if !j.Committed {
			t += "not "
		}
		t += "committed"
		if j.Revoked {
			t += ", revoked"
		}
		lines = append(lines, t)
	}
	if n := x.Alloc.ExcludedBytes; n > 0 {
		lines = append(lines, number(n, "byte")+" named by the metadata were left out")
	}
	return strings.Join(lines, "\n")
}

func decryptedText(x *evidence.Decryption) string {
	out := "a decrypted copy (" + x.Scheme + "); the encrypted original stays in the case"
	if x.Role == evidence.DecryptedDatabase && x.LogSearch != "found" && x.LogSearch != "explicit" {
		out += fmt.Sprintf("\nmade without a write-ahead log (the search for it ended: %q): later changes can be missing", x.LogSearch)
	}
	if x.Scheme == evidence.SchemeIOSBackup && x.Padding != "valid" && x.Padding != "empty" {
		out += "\nits end is missing or damaged"
	}
	if n := x.DeclaredSize; n != nil {
		out += "\nthe backup states a size of " + number(*n, "byte")
	}
	if x.FailedPages > 0 {
		out += "\n" + number(x.FailedPages, "page") + " failed the check and hold zeros here: their content is not known"
	}
	return out
}
