package artparse

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/recrun"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	_ "github.com/rbenzing/minutiae/internal/recordtypes/all" // registers the payload validators Check relies on
)

// Options configures a Host. The unexported fields are test seams, set only from
// export_test.go.
type Options struct {
	Limits parse.Limits
	Namers []Namer // nil = DefaultNamers()
	// RelaxedSync runs every job's record batches with synchronous=NORMAL (records.WriterOptions.RelaxedSync, ruling D89):
	// explicit and audited, off by default.
	RelaxedSync bool
	// UnmappedLocatorCap lowers the number of unmapped-row locators a typed recovery job remembers (0 = the
	// default, 1<<16); past it the job honors no claim. A value above the default is ignored.
	UnmappedLocatorCap int

	skipLimitMinimums bool          // accept Timeout, GracePeriod and ProbeTimeout below the production minimums
	source            caseSource    // replaces the case as the reader of the manifest and audit log
	newWriter         writerFactory // replaces records.NewWriter
	onOpen            func(artifactID string)
	afterSize         func(artifactID string) // called once the file is open and its size checked, before it is read
	afterStart        func()
	wrapFile          func(artFile) artFile                       // wraps the opened artifact file (test seam: fault injection)
	batchRows         int                                         // records.WriterOptions.BatchRows of every job (0 = the writer default)
	auditHook         func(action string, d map[string]any) error // called before each host audit append; an error refuses the append
	maxUnmapped       int                                         // lowers the unmapped-locator bound of every recovery job (0 = the default)
	typedRun          typedRunner                                 // replaces recrun.Run (test seam)
	residueRun        residueRunner                               // replaces resrun.Run (test seam)
	scanMaxSize       int64                                       // lowers ScanMaxSize (0 = the default)
	maxScanFindings   int                                         // lowers MaxScanFindings (0 = the default)

	batchBytes        int64                           // lowers maxBatchBytes (0 = the default)
	maxFilesRows      int                             // iosbackup.Options.MaxRows of a Manifest.db read (0 = the default cap)
	resolveBudget     func(limit int64) *parse.Budget // replaces parse.NewBudget for backup resolution
	afterManifestRead func()                          // called after a Manifest.db was read, before it is used
}

// Host holds the case, the registry and the options.
type Host struct {
	c               *evidence.Case
	src             caseSource
	registry        []Registered
	namers          []Namer
	limits          parse.Limits
	newWriter       writerFactory
	onOpen          func(artifactID string)
	afterSize       func(artifactID string)
	afterSt         func()
	wrapFile        func(artFile) artFile
	batchRows       int
	relaxed         bool
	auditHook       func(action string, d map[string]any) error
	noPropagate     bool // test seam: the emitters skip recovered-ness propagation
	maxUnmapped     int  // test seam: the unmapped-locator bound of a recovery job (0 = the default)
	typedRun        typedRunner
	residueRun      residueRunner
	scanMaxSize     int64 // test seam: the size above which --scan counts an artifact (0 = ScanMaxSize)
	maxScanFindings int   // test seam: the findings a scan keeps (0 = MaxScanFindings)

	batchBytes        int64
	maxFilesRows      int
	resolveBudget     func(limit int64) *parse.Budget
	afterManifestRead func()
	nameCalls         atomic.Int64 // Host.name calls (test seam: the lookup index builds once)
}

// Production minimums that skipLimitMinimums lowers (the same numbers
// parse.Limits.Validate enforces).
const (
	minTimeout      = time.Second
	minGracePeriod  = 10 * time.Millisecond
	minProbeTimeout = 100 * time.Millisecond
)

// New makes a host over a case and a registry. Names must be unique, the limits
// must pass parse.Limits.Validate (the production minimums) and every parser must
// pass Check.
func New(c *evidence.Case, ps []Registered, opt Options) (*Host, error) {
	if c == nil {
		return nil, errors.New("artparse: no case")
	}
	lim := opt.Limits
	if opt.skipLimitMinimums {
		lim.Timeout = max(lim.Timeout, minTimeout)
		lim.GracePeriod = max(lim.GracePeriod, minGracePeriod)
		lim.ProbeTimeout = max(lim.ProbeTimeout, minProbeTimeout)
	}
	if err := lim.Validate(); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, r := range ps {
		if r.p == nil {
			return nil, errors.New("artparse: a parser was not made by Register")
		}
		if names[r.meta.Name] {
			return nil, fmt.Errorf("artparse: two parsers are named %q", r.meta.Name)
		}
		names[r.meta.Name] = true
		if err := r.Check(); err != nil {
			return nil, err
		}
		if len(r.meta.Claims) > 0 && r.recoverHash == "" {
			return nil, fmt.Errorf("artparse: parser %s: %w", r.meta.Name, ErrNoRecoveryIdentity)
		}
		if _, residues := r.p.(parse.ResidueMapper); residues && len(r.meta.Claims) == 0 {
			return nil, fmt.Errorf("artparse: parser %s: %w", r.meta.Name, ErrResiduesWithoutClaims)
		}
	}
	if err := checkClaimUniqueness(ps); err != nil {
		return nil, err
	}
	if opt.maxUnmapped == 0 && opt.UnmappedLocatorCap > 0 && opt.UnmappedLocatorCap < maxUnmappedLocators {
		opt.maxUnmapped = opt.UnmappedLocatorCap
	}
	h := &Host{
		c: c, registry: slices.Clone(ps), namers: opt.Namers, limits: opt.Limits,
		src: opt.source, newWriter: opt.newWriter, onOpen: opt.onOpen, afterSize: opt.afterSize, afterSt: opt.afterStart, wrapFile: opt.wrapFile,
		batchRows: opt.batchRows, auditHook: opt.auditHook, relaxed: opt.RelaxedSync, maxUnmapped: opt.maxUnmapped, typedRun: opt.typedRun, residueRun: opt.residueRun, scanMaxSize: opt.scanMaxSize, maxScanFindings: opt.maxScanFindings,
		batchBytes: opt.batchBytes, maxFilesRows: opt.maxFilesRows, resolveBudget: opt.resolveBudget, afterManifestRead: opt.afterManifestRead,
	}
	if h.src == nil {
		h.src = c
	}
	if h.namers == nil {
		h.namers = DefaultNamers()
	}
	if h.newWriter == nil {
		h.newWriter = newRecordsWriter
	}
	if h.typedRun == nil {
		h.typedRun = recrun.Run
	}
	if h.residueRun == nil {
		h.residueRun = resrun.Run
	}
	return h, nil
}

// ParserRef selects a parser by name, optionally pinned to a version.
type ParserRef struct{ Name, Version string }

// Selection narrows discovery.
type Selection struct {
	Parsers          []ParserRef // empty = every parser
	Artifacts        []string    // empty = every eligible artifact
	Reparse          bool
	IncludeSnapshots bool
	IncludeRecovered bool // recovered and carved artifacts (and artifacts with a recovered ancestor) are input
	// Scan is a Plan option (4h-R9): Plan also probes every selected parser on the eligible artifacts no glob matched.
	// Run and RecoverTyped refuse it (ErrSelection); it excludes Artifacts.
	Scan bool

	// admitRecovered admits these artifacts as recovered input without making their jobs explicit
	// (RecoverTyped's OnlyPrimary and the companions it expects): the jobs stay glob-matched and Probe-checked
	// like any other.
	admitRecovered map[string]bool
}

// ErrSelection is an unknown parser or a NAME@VERSION this build does not hold.
var ErrSelection = errors.New("invalid selection")

// Member is one artifact of a bundle.
type Member struct {
	Role                     string
	Artifact                 evidence.ManifestRecord
	Logical, Platform, Namer string
	Snapshot                 *parse.SnapshotInfo
	NamerSource              *ArtifactRef // the Manifest.db that named it (the ios-backup namer only)

	original string // of a decrypted backup file: the acquisition of its encrypted original
}

// Reasons decided from the manifest alone, which hold for every parser (a scan lists them once per artifact).
const (
	reasonOutsideLayout    = "manifest path outside the acquisition layout"
	reasonEncryptedContent = "encrypted content (sub-project 10)"
)

// Job statuses Discover produces.
const (
	StatusNew           = "new"
	StatusAlreadyParsed = "already-parsed"
	StatusStaleBundle   = "stale-bundle"
	StatusUnparsed      = "unparsed"
)

// Job is one parser over one bundle of artifacts of one acquisition.
type Job struct {
	N        int
	Parser   Registered
	Primary  Member
	Others   map[string]Member
	Explicit bool   // the primary was named with --artifact (no glob match, Probe decides)
	Status   string // new | already-parsed | stale-bundle | unparsed | skipped | refused
	Reason   string
	// Batch: the primary and the Others are files the parser reads each on its own (parse.InputSpec.Batch), not one bundle.
	Batch bool

	group    string  // the candidate group of the primary: a batch never crosses it
	borrowed *source // a scan job: the primary source the scan already loaded (the bundle uses it and never closes it)
}

// Counts tell what discovery saw.
type Counts struct {
	Manifest, NotParserInput, SnapshotExcluded, RecoveredExcluded int
	ByKind                                                        map[string]int    // every manifest record, by source kind
	MissingRole                                                   map[string]int    // discovered jobs dropped for a missing required role, by parser name
	ReadAsCopy                                                    int               // encrypted backup files, and repeated copies, that another decrypted copy stands for
	Unnamed                                                       map[string]int    // eligible artifacts with no logical path, by reason
	UnnamedList                                                   []UnnamedArtifact // the same artifacts, by artifact id
}

// UnnamedArtifact is an eligible artifact no namer gave a logical path.
type UnnamedArtifact struct{ ArtifactID, Path, Reason string }

// candidate is a manifest record with the logical path a namer gave it.
type candidate struct {
	rec      evidence.ManifestRecord
	logical  Logical
	named    bool
	snapshot *parse.SnapshotInfo
	group    string // acquisition and snapshot: a bundle never crosses it
	layoutOK bool   // the manifest path has the artifacts/<device>/<acquisition>/<rest> form
	backup   string // backupKey of the backup that named it (ios-backup namer only)
}

func (c *candidate) member(role string, env Env) Member {
	m := Member{Role: role, Artifact: c.rec, Logical: c.logical.Path, Platform: c.logical.Platform, Namer: c.logical.Namer, Snapshot: c.snapshot}
	if bm := env.Backups[c.backup]; c.backup != "" && bm != nil && bm.Resolution.ManifestDB != nil {
		src := *bm.Resolution.namedFrom()
		m.NamerSource = &src
	}
	if evidence.IsDecryptedBackupFile(c.rec) && env.record != nil {
		if p, ok := env.record(namingID(c.rec)); ok {
			m.original = acquisitionOf(p)
		}
	}
	if !c.named {
		switch c.rec.Source.Kind {
		case "backup":
			m.Platform = parse.PlatformIOS
		case "file":
			m.Platform = env.DevicePlatform[c.rec.Source.DeviceID]
		}
	}
	return m
}

// acquisitionKey is the acquisition of a manifest path: the first three
// components, artifacts/<device>/<acquisition>. That is the layout
// evidence.Case.NewArtifact (and so Capture) constructs: it sanitises the device
// and acquisition ids to single path components (no slash), so two artifacts are
// of one acquisition exactly when these three components agree.
// TestAcquisitionKeyFollowsTheNewArtifactLayout builds artifacts through
// NewArtifact and Capture and pins this.
func acquisitionKey(p string) (string, bool) {
	parts := strings.Split(p, "/")
	if len(parts) < 4 || parts[0] != "artifacts" || parts[1] == "" || parts[2] == "" || parts[3] == "" {
		return "", false
	}
	return strings.Join(parts[:3], "/"), true
}

func snapshotKey(s *parse.SnapshotInfo) string {
	if s == nil {
		return ""
	}
	return fmt.Sprintf("%s\x00%d", s.Name, s.Xid)
}

// Discover builds the jobs of a selection from the snapshot alone: it never
// opens an artifact and never re-reads the manifest.
func (h *Host) Discover(ctx context.Context, snap *Snapshot, sel Selection) ([]Job, Counts, error) {
	return h.discoverIn(ctx, snap, sel, h.registry)
}

// discoverIn is Discover over the given registry (the host's, or the recovery views of its claiming
// parsers).
func (h *Host) discoverIn(ctx context.Context, snap *Snapshot, sel Selection, registry []Registered) ([]Job, Counts, error) {
	jobs, counts, _, err := h.discoverFull(ctx, snap, sel, registry)
	return jobs, counts, err
}

// discovered is the candidate set discovery built, kept for the scan (it sees what no glob matched).
type discovered struct {
	cands  []*candidate
	groups map[string][]*candidate
}

// discoverFull is discoverIn that also returns the candidates and their groups.
func (h *Host) discoverFull(ctx context.Context, snap *Snapshot, sel Selection, registry []Registered) ([]Job, Counts, *discovered, error) {
	counts := Counts{Manifest: len(snap.records), ByKind: map[string]int{}, MissingRole: map[string]int{}, Unnamed: map[string]int{}}
	explicit := make(map[string]bool, len(sel.Artifacts)) // named with --artifact: recovered input is admitted for these alone
	for _, id := range sel.Artifacts {
		explicit[id] = true
	}
	var cands []*candidate
	for _, m := range snap.records {
		counts.ByKind[m.Source.Kind]++
		ancestor := false
		if m.Source.Kind == "extract" || m.Source.Kind == evidence.KindDecrypt {
			_, ancestor = snap.recoveryTrail(m.ID)
		}
		ok, _, excl := classify(m, sel.IncludeSnapshots, sel.IncludeRecovered || explicit[m.ID] || sel.admitRecovered[m.ID], ancestor)
		switch {
		case excl == exclSnapshot:
			counts.SnapshotExcluded++
		case excl == exclRecovered:
			counts.RecoveredExcluded++
		case !ok:
			counts.NotParserInput++
		case snap.readAsCopy(m) && !explicit[m.ID]:
			counts.ReadAsCopy++
		default:
			cands = append(cands, h.name(m, snap.env))
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].rec.ID < cands[j].rec.ID })
	for _, c := range cands {
		if !c.named {
			reason := WhyNoLogical(c.rec, snap.env)
			counts.Unnamed[reason]++
			counts.UnnamedList = append(counts.UnnamedList, UnnamedArtifact{ArtifactID: c.rec.ID, Path: c.rec.Path, Reason: reason})
		}
	}
	byID := make(map[string]*candidate, len(cands))
	groups := map[string][]*candidate{}
	for _, c := range cands {
		byID[c.rec.ID] = c
		groups[c.group] = append(groups[c.group], c)
	}

	parsers, err := selectParsersFrom(registry, sel.Parsers)
	if err != nil {
		return nil, counts, nil, err
	}
	var jobs []Job
	if len(sel.Artifacts) > 0 {
		explicit, err := h.explicitCandidates(snap, byID, sel)
		if err != nil {
			return nil, counts, nil, err
		}
		for _, r := range parsers {
			for _, c := range explicit {
				if job, ok := h.bundle(r, c, groups, snap.env, true); ok {
					jobs = append(jobs, job)
				}
			}
		}
	} else {
		for _, r := range parsers {
			globs, err := compilePrimary(r)
			if err != nil {
				return nil, counts, nil, err
			}
			for _, c := range cands {
				if c.named && matchesAny(globs, c.logical.Path) {
					if job, ok := h.bundle(r, c, groups, snap.env, false); ok {
						jobs = append(jobs, job)
					} else {
						counts.MissingRole[r.meta.Name]++
					}
				}
			}
		}
	}
	for i := range jobs {
		if jobs[i].Status == "" {
			if err := h.statusFromRuns(ctx, &jobs[i]); err != nil {
				return nil, counts, nil, err
			}
		}
	}
	jobs = h.batch(jobs, snap)
	for i := range jobs {
		jobs[i].N = i + 1
	}
	return jobs, counts, &discovered{cands: cands, groups: groups}, nil
}

// maxBatchBytes bounds the files of one batch together: they are hashed again within recheckTimeout after the job. A larger
// file is a job of its own.
const maxBatchBytes = 4 << 30

// batch joins the one-file jobs of a parser that reads batches: files of one group, platform and status, in the order of the
// jobs. An ingest costs a read of the manifest and of the audit log, so one per file would cost the square of their number.
// A recovered file stays alone, because its state holds for every record of its job, and so does a file the examiner named,
// whose own Probe decides.
func (h *Host) batch(jobs []Job, snap *Snapshot) []Job {
	type key struct{ parser, group, platform, status string }
	type fill struct {
		job   int
		bytes int64
	}
	limit := int64(maxBatchBytes)
	if h.batchBytes > 0 {
		limit = h.batchBytes
	}
	open := map[key]fill{}
	out := make([]Job, 0, len(jobs))
	for _, j := range jobs {
		most := j.Parser.meta.Inputs[0].Batch
		if most == 0 || j.Explicit || j.Status == StatusUnparsed || snap.recoveredInput(j.Primary.Artifact.ID) != nil {
			out = append(out, j)
			continue
		}
		k, size := key{j.Parser.meta.Name, j.group, j.Primary.Platform, j.Status}, j.Primary.Artifact.Size
		if f, ok := open[k]; ok && len(out[f.job].Others)+1 < most && size <= limit-f.bytes {
			role := parse.BatchRole(len(out[f.job].Others) + 1)
			m := j.Primary
			m.Role = role
			out[f.job].Others[role] = m
			f.bytes += size
			open[k] = f
			continue
		}
		j.Batch = true
		open[k] = fill{len(out), size}
		out = append(out, j)
	}
	return out
}

// name gives a record its logical path: the first namer that answers.
func (h *Host) name(m evidence.ManifestRecord, env Env) *candidate {
	h.nameCalls.Add(1)
	c := &candidate{rec: m}
	if d := m.Source.Derived; d != nil && d.Snapshot != nil {
		c.snapshot = &parse.SnapshotInfo{Name: d.Snapshot.Name, Xid: d.Snapshot.Xid}
	}
	key, ok := acquisitionKey(m.Path)
	c.layoutOK = ok
	if !ok {
		key = "\x02" + m.ID // alone in its group: it is never bundled with anything
	}
	c.group = key + "\x01" + snapshotKey(c.snapshot)
	if m.Source.Kind == evidence.KindDecrypt {
		h.nameDecrypted(c, env)
		return c
	}
	for _, n := range h.namers {
		if l, ok := n.Logical(m, env); ok {
			c.logical, c.named = l, true
			if l.Namer == "ios-backup" {
				// a bundle never crosses a backup directory (4E-R33)
				if acq, dir, _, ok := backupPathOf(m); ok {
					c.backup = backupKey(acq, dir)
					c.group += "\x03" + dir
				}
			}
			break
		}
	}
	return c
}

// nameDecrypted gives a decrypted copy the logical path of the encrypted database it belongs to (a log: that path and
// "-wal"). Its own file name is a label and is never read.
func (h *Host) nameDecrypted(c *candidate, env Env) {
	id := namingID(c.rec)
	if id == "" || env.record == nil {
		return
	}
	db, ok := env.record(id)
	if !ok || db.Source.Kind == evidence.KindDecrypt {
		return
	}
	p := h.name(db, env)
	if !p.named {
		return
	}
	c.logical, c.named, c.backup = p.logical, true, p.backup
	if c.rec.Source.Derived.Decryption.Role == evidence.DecryptedLog {
		c.logical.Path += "-wal"
	}
	if evidence.IsDecryptedBackupFile(c.rec) {
		c.group = p.group + "\x04" // the copies of one backup belong together, whichever run wrote them
	}
}

func (h *Host) selectParsers(refs []ParserRef) ([]Registered, error) {
	return selectParsersFrom(h.registry, refs)
}

func selectParsersFrom(registry []Registered, refs []ParserRef) ([]Registered, error) {
	if len(refs) == 0 {
		return registry, nil
	}
	want := map[string]bool{}
	for _, ref := range refs {
		var found bool
		for _, r := range registry {
			if r.meta.Name == ref.Name && (ref.Version == "" || r.meta.Version == ref.Version) {
				found = true
				want[r.meta.Name] = true
			}
		}
		if !found {
			if ref.Version != "" {
				return nil, fmt.Errorf("%w: this build holds no parser %s@%s", ErrSelection, ref.Name, ref.Version)
			}
			return nil, fmt.Errorf("%w: unknown parser %q", ErrSelection, ref.Name)
		}
	}
	var out []Registered
	for _, r := range registry {
		if want[r.meta.Name] {
			out = append(out, r)
		}
	}
	return out, nil
}

// explicitCandidates resolves --artifact ids: each must be in the manifest and
// eligible. Duplicates collapse; the result is in artifact id order.
func (h *Host) explicitCandidates(snap *Snapshot, byID map[string]*candidate, sel Selection) ([]*candidate, error) {
	seen := map[string]bool{}
	var out []*candidate
	for _, id := range sel.Artifacts {
		m, ok := snap.Record(id)
		if !ok {
			return nil, fmt.Errorf("%w: %q", evidence.ErrUnknownArtifact, id)
		}
		if ok, why := Eligible(m, sel.IncludeSnapshots, true); !ok {
			return nil, fmt.Errorf("%w: %s: %s", ErrNotParserInput, id, why)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, byID[id])
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rec.ID < out[j].rec.ID })
	return out, nil
}

func compilePrimary(r Registered) ([]*parse.Glob, error) {
	var out []*parse.Glob
	for _, pat := range r.meta.Inputs[0].Globs {
		g, err := parse.CompileGlob(pat)
		if err != nil {
			return nil, fmt.Errorf("parser %s: %w", r.meta.Name, err)
		}
		out = append(out, g)
	}
	return out, nil
}

func matchesAny(gs []*parse.Glob, logical string) bool {
	for _, g := range gs {
		if g.Match(logical) {
			return true
		}
	}
	return false
}

// bundle builds the job of parser r over primary p: for every other role the
// artifacts of the same acquisition and the same snapshot (or none) that match
// its relative globs or companion suffixes. ok is false when a required role has
// no match (and the job is not explicit).
func (h *Host) bundle(r Registered, p *candidate, groups map[string][]*candidate, env Env, explicit bool) (Job, bool) {
	job := Job{Parser: r, Primary: p.member(r.meta.Inputs[0].Role, env), Others: map[string]Member{}, Explicit: explicit, group: p.group}
	if !p.layoutOK {
		job.Status = StatusUnparsed
		job.Reason = reasonOutsideLayout
		return job, true
	}
	var missing []string
	for _, in := range r.meta.Inputs[1:] {
		var matches []*candidate
		if p.named {
			matches = roleMatches(in, p, groups[p.group])
		}
		switch {
		case len(matches) == 0 && in.Required:
			missing = append(missing, in.Role)
		case len(matches) == 1:
			job.Others[in.Role] = matches[0].member(in.Role, env)
		case len(matches) > 1:
			ids := make([]string, len(matches))
			for i, m := range matches {
				ids[i] = m.rec.ID
			}
			job.Status = StatusUnparsed
			job.Reason = appendReason(job.Reason, fmt.Sprintf("ambiguous companion for role %s: %s", in.Role, strings.Join(ids, ", ")))
		}
	}
	if encryptedContent(job) {
		job.Status = StatusUnparsed
		job.Reason = appendReason(job.Reason, reasonEncryptedContent)
	}
	if encryptedBackup(job, env) {
		job.Status = StatusUnparsed
		job.Reason = appendReason(job.Reason, reasonEncrypted)
	}
	if len(missing) > 0 {
		if !explicit {
			return Job{}, false
		}
		job.Status = StatusUnparsed
		job.Reason = appendReason(job.Reason, "required role not found: "+strings.Join(missing, ", "))
	}
	return job, true
}

func appendReason(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// roleMatches returns the candidates of one group that fill role in for primary
// p, in artifact id order (the group is sorted by id).
func roleMatches(in parse.InputSpec, p *candidate, group []*candidate) []*candidate {
	var globs []*parse.Glob
	for _, pat := range in.Globs {
		if g, err := parse.CompileGlob(pat); err == nil {
			globs = append(globs, g)
		}
	}
	var out []*candidate
	for _, c := range group {
		if c == p || !c.named {
			continue
		}
		hit := false
		for _, g := range globs {
			if g.MatchRelative(p.logical.Path, c.logical.Path) {
				hit = true
			}
		}
		for _, suffix := range in.Companions {
			if c.logical.Path == p.logical.Path+suffix {
				hit = true
			}
		}
		if hit {
			out = append(out, c)
		}
	}
	return out
}

// statusFromRuns sets new, already-parsed or stale-bundle from the runs the
// records database holds over the bundle's artifacts.
func (h *Host) statusFromRuns(ctx context.Context, j *Job) error {
	members := []Member{j.Primary}
	roles := make([]string, 0, len(j.Others))
	for role := range j.Others {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		members = append(members, j.Others[role])
	}
	var uncovered []string
	for _, m := range members {
		done, err := records.AlreadyIngested(ctx, h.c, m.Artifact.ID, j.Parser.Identity())
		if err != nil {
			return err
		}
		if !done {
			uncovered = append(uncovered, m.Artifact.ID)
		}
	}
	switch {
	case len(uncovered) == len(members):
		j.Status = StatusNew
	case len(uncovered) == 0:
		j.Status = StatusAlreadyParsed
	default:
		j.Status = StatusStaleBundle
		j.Reason = "not covered by an earlier run: " + strings.Join(uncovered, ", ")
	}
	return nil
}

// encryptedContent reports whether any member of the job is encrypted content
// (a filesystem extract flagged Derived.Encrypted): such a job is never run.
func encryptedContent(j Job) bool {
	if d := j.Primary.Artifact.Source.Derived; d != nil && d.Encrypted {
		return true
	}
	for _, m := range j.Others {
		if d := m.Artifact.Source.Derived; d != nil && d.Encrypted {
			return true
		}
	}
	return false
}

// acquisitionOf is parse.Artifact.Acquisition for a manifest record: its acquisitionKey, or "" (unknown, never
// equal to another) when the path does not follow the NewArtifact layout.
func acquisitionOf(rec evidence.ManifestRecord) string {
	key, _ := acquisitionKey(rec.Path)
	return key
}
