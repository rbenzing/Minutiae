package records

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rbenzing/minutiae/internal/evidence"
)

// Get returns the record with that id with everything stored for it: body,
// payload (the canonical bytes exactly as stored), secondary times, the batch
// and run it belongs to, the artifact's manifest record and the run that
// superseded it, if any. ErrNotFound when there is no such record.
//
// A record whose artifact id is not exactly one manifest record is an integrity
// error (evidence.ErrIntegrity, exit 4; one that is in no manifest record also
// wraps evidence.ErrUnknownArtifact): `case verify` reports the details. A
// missing, empty, corrupt or torn audit log is an integrity error too; a plain
// I/O error reading it stays a plain error.
//
// The manifest and the audit log are read after the database transaction has
// closed, so they can differ in time from the row read. That is safe: the case
// lock excludes other processes, and an ingest in this process between the two
// reads can only add artifacts and audit entries, which the chain of an already
// stored record never needs.
//
// The audit chain is NOT verified here (E3): the binding of each hop to its audit entry reads the
// log without re-checking its hash chain, so a binding shown as proven holds only as far as the log
// is intact. `case verify` recomputes the chain; run it before relying on a provenance result.
func (r *Reader) Get(ctx context.Context, id int64) (Full, error) {
	var full Full
	err := r.c.ReadRecordsTx(ctx, func(h evidence.ReadHandle) error {
		have, err := hasSuperseded(ctx, h)
		if err != nil {
			return err
		}
		full, err = storedFull(ctx, h, id, have, newRunCache())
		return err
	})
	if err != nil {
		return Full{}, r.integrity(err)
	}
	v, err := r.manifestView()
	if err != nil {
		return Full{}, fmt.Errorf("records: record %d: %w", id, err)
	}
	if _, err := v.artifact(full.ArtifactID); err != nil { // decided before the log is read
		return Full{}, fmt.Errorf("records: record %d: %w", id, err)
	}
	if err := v.loadAudit(r); err != nil {
		return Full{}, err
	}
	if err := r.attach(&full, v); err != nil {
		return Full{}, err
	}
	return full, nil
}

// runCache keeps what records of one ingest share, for the length of one read (nothing is written meanwhile).
type runCache struct {
	runs map[string]*RunInfo
	by   map[[2]string]string // ingest id, artifact id -> the superseding ingest
}

func newRunCache() *runCache {
	return &runCache{runs: map[string]*RunInfo{}, by: map[[2]string]string{}}
}

// storedFull reads everything the database stores for record id; attach adds what the manifest and the audit log say.
func storedFull(ctx context.Context, h evidence.ReadHandle, id int64, have bool, rc *runCache) (Full, error) {
	var full Full
	var body sql.NullString
	var payload string
	q := "SELECT " + rowColumns + ", " + supersededColumn(have) + ", r.body, r.payload" +
		fromRecords + joinParsers + joinBatches + " WHERE r.id = ?"
	row, err := scanRow(h.QueryRowContext(ctx, q, id), &body, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return Full{}, fmt.Errorf("%w: id %d", ErrNotFound, id)
	}
	if err != nil {
		return Full{}, fmt.Errorf("records: get %d: %w", id, err)
	}
	full.Row, full.Body, full.Payload = row, body.String, json.RawMessage(payload)
	if full.Times, err = recordTimes(ctx, h, id); err != nil {
		return Full{}, err
	}
	if full.Batch, err = batchOf(ctx, h, id); err != nil {
		return Full{}, err
	}
	run, ok := rc.runs[row.IngestID]
	if !ok {
		if run, err = runOf(ctx, h, row.IngestID); err != nil {
			return Full{}, err
		}
		rc.runs[row.IngestID] = run
	}
	full.Run = run
	key := [2]string{row.IngestID, row.ArtifactID}
	superseding, ok := rc.by[key]
	if !ok {
		var by sql.NullString
		err = h.QueryRowContext(ctx, evidence.SupersededBySQL, row.IngestID, row.ArtifactID).Scan(&by)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Full{}, fmt.Errorf("records: superseded-by of %d: %w", id, err)
		}
		superseding = by.String
		rc.by[key] = superseding
	}
	full.SupersededBy = superseding
	return full, nil
}

// caseView is the manifest and the audit log of the case, read once and indexed for attach.
type caseView struct {
	man     []evidence.ManifestRecord
	pos     map[string][]int // artifact id -> its manifest positions
	byID    map[string]evidence.ManifestRecord
	ix      *evidence.ManifestIndex
	audit   *evidence.AuditIndex
	batches batchSeqs
	gaps    map[string]*IngestGap
}

func (r *Reader) manifestView() (*caseView, error) {
	man, err := r.c.Manifest()
	if err != nil {
		return nil, fmt.Errorf("manifest unreadable: %w", err)
	}
	v := &caseView{man: man, pos: positions(man), byID: make(map[string]evidence.ManifestRecord, len(man)), ix: evidence.NewManifestIndex(man)}
	for _, m := range man {
		if _, dup := v.byID[m.ID]; !dup {
			v.byID[m.ID] = m // a duplicate id is reported by the chain, the first record is shown
		}
	}
	return v, nil
}

func (v *caseView) loadAudit(r *Reader) error {
	entries, err := r.c.ReadAudit()
	if err != nil {
		// a corrupt or torn log wraps evidence.ErrIntegrity (exit 4); an I/O error stays plain
		return fmt.Errorf("records: %w", err)
	}
	if len(entries) == 0 {
		// the case was created with an audit log: a missing or empty one is damage
		return fmt.Errorf("%w: records: the audit log is missing or empty; run: minutiae case verify --case %s", evidence.ErrIntegrity, r.c.Dir)
	}
	v.audit, v.batches, v.gaps = evidence.NewAuditIndex(entries), indexBatches(entries), map[string]*IngestGap{}
	gaps, err := r.c.IngestGapsFrom(entries)
	if err != nil {
		return r.integrity(fmt.Errorf("records: %w", err))
	}
	for i := range gaps {
		v.gaps[gaps[i].IngestID] = &gaps[i]
	}
	return nil
}

// attach adds to full what the manifest and the audit log of v say about it.
func (r *Reader) attach(full *Full, v *caseView) error {
	art, err := v.artifact(full.ArtifactID)
	if err != nil {
		return fmt.Errorf("records: record %d: %w", full.ID, err)
	}
	full.Artifact, full.ArtifactIncomplete = art, art.Incomplete
	if full.Batch.AuditSeq, err = v.batches.seq(full.Batch); err != nil {
		return r.integrity(fmt.Errorf("records: record %d: %w", full.ID, err))
	}
	full.Gap = v.gaps[full.IngestID]
	full.Provenance = resolveChainAt(v.man, v.pos, v.audit, full.ArtifactID)
	r.resolveRecovery(&full.Provenance, full.Row, v.byID)
	if len(full.Provenance.Chain) > 0 && full.Provenance.Chain[0].Artifact.Source.Derived == nil {
		full.Provenance.Notes = append(full.Provenance.Notes, "artifact is not derived: no image offset")
	}
	r.resolveOffsets(&full.Provenance, v.ix, full.Range)
	return nil
}

func recordTimes(ctx context.Context, h evidence.ReadHandle, id int64) ([]evidence.RecordTime, error) {
	rows, err := h.QueryContext(ctx, `SELECT kind, ts, ts_basis, tz_offset_min FROM record_times WHERE record_id = ? ORDER BY kind`, id)
	if err != nil {
		return nil, fmt.Errorf("records: times of %d: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	var out []evidence.RecordTime
	for rows.Next() {
		var t evidence.RecordTime
		var tz sql.NullInt64
		if err := rows.Scan(&t.Kind, &t.TS, &t.Basis, &tz); err != nil {
			return nil, fmt.Errorf("records: times of %d: %w", id, err)
		}
		if tz.Valid {
			t.TZOffsetMin = &tz.Int64
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("records: times of %d: %w", id, err)
	}
	return out, nil
}

// batchOf reads the batch row of record id (zero when the row is missing).
func batchOf(ctx context.Context, h evidence.ReadHandle, id int64) (BatchInfo, error) {
	var b BatchInfo
	err := h.QueryRowContext(ctx, `SELECT b.ingest_id, b.batch_no, b.digest, b.first_id, b.count, b.created
		FROM records r JOIN record_batches b ON b.batch_id = r.batch_id WHERE r.id = ?`, id).
		Scan(&b.IngestID, &b.BatchNo, &b.Digest, &b.FirstID, &b.Count, &b.Created)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return BatchInfo{}, fmt.Errorf("records: batch of %d: %w", id, err)
	}
	return b, nil
}

// runOf reads the run row of an ingest (nil when there is none).
func runOf(ctx context.Context, h evidence.ReadHandle, ingestID string) (*RunInfo, error) {
	if ingestID == "" {
		return nil, nil
	}
	var run RunInfo
	var analysis, hash sql.NullString
	err := h.QueryRowContext(ctx, `SELECT ru.end_seq, ru.ingest_id, ru.analysis_id, p.name, p.version, p.hash, ru.outcome,
			ru.batches, ru.records, ru.first_id, ru.last_id, ru.ended
		FROM record_runs ru LEFT JOIN parsers p ON p.id = ru.parser_id WHERE ru.ingest_id = ?`, ingestID).
		Scan(&run.ID, &run.IngestID, &analysis, &run.Parser, &run.ParserVersion, &hash, &run.Outcome,
			&run.Batches, &run.Records, &run.FirstID, &run.LastID, &run.Ended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("records: run %q: %w", ingestID, err)
	}
	run.AnalysisID, run.ParserHash, run.AuditSeq = analysis.String, hash.String, run.ID
	return &run, nil
}

// batchSeqs finds the audit sequence of the records.batch entry of a batch.
type batchSeqs struct {
	bySeq map[batchKey]int64
	// undecodable is the first batch entry this build cannot decode (a newer layout included,
	// evidence.ErrAuditLayoutNewer); the entries after it are not indexed.
	undecodable error
}

type batchKey struct {
	ingest string
	no     int
}

func indexBatches(entries []evidence.AuditEntry) batchSeqs {
	s := batchSeqs{bySeq: map[batchKey]int64{}}
	for _, e := range entries {
		if e.Action != evidence.ActionBatch {
			continue
		}
		d, err := evidence.DecodeDetails[evidence.BatchCommit](e.Details)
		if err != nil {
			s.undecodable = fmt.Errorf("%w: audit seq %d: %s: %w", evidence.ErrIntegrity, e.Seq, e.Action, err)
			return s
		}
		k := batchKey{d.IngestID, d.BatchNo}
		if _, dup := s.bySeq[k]; !dup {
			s.bySeq[k] = e.Seq
		}
	}
	return s
}

// seq is 0 when the batch row is missing or the log holds no entry of b (verify reports that; a reader only shows
// provenance). When an entry could not be decoded, a batch not found before it is an integrity-class error: this build
// cannot say which entry is the batch's, and "no entry" would be a lie.
func (s batchSeqs) seq(b BatchInfo) (int64, error) {
	if b.IngestID == "" {
		return 0, nil
	}
	if n, ok := s.bySeq[batchKey{b.IngestID, b.BatchNo}]; ok {
		return n, nil
	}
	return 0, s.undecodable
}

// artifact resolves id as an artifact id and nothing else: no fallback to a
// manifest path (as Case.FindArtifact has), so a record whose artifact_id was
// rewritten to another artifact's path cannot silently show that artifact. No
// match is evidence.ErrIntegrity wrapping evidence.ErrUnknownArtifact; more than
// one is evidence.ErrIntegrity.
func (v *caseView) artifact(id string) (evidence.ManifestRecord, error) {
	switch at := v.pos[id]; len(at) {
	case 0:
		// the database says a record came from this artifact and the manifest has no such
		// artifact: the case is inconsistent (verify P1), not a bad request
		return evidence.ManifestRecord{}, fmt.Errorf("%w: %w: %q", evidence.ErrIntegrity, evidence.ErrUnknownArtifact, id)
	case 1:
		return v.man[at[0]], nil
	default:
		return evidence.ManifestRecord{}, fmt.Errorf("%w: artifact id %q appears %d times in the manifest", evidence.ErrIntegrity, id, len(at))
	}
}
