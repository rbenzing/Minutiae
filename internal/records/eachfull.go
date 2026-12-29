package records

import (
	"context"
	"fmt"

	"github.com/rbenzing/minutiae/internal/evidence"
)

const (
	eachPage  = 500     // rows listed at a time
	eachBytes = 8 << 20 // body and payload bytes held before they are handed on (one record can exceed it)
)

// EachFull calls fn with every record f selects, in the order of List, each equal to what Get returns for it. The
// manifest and the audit log are read once, so a walk costs records plus log, not records times log; memory is bounded
// by a page of rows and eachBytes. Records share pointers (Run, Gap): fn must not change them. fn runs outside any read
// transaction; its error ends the walk and is returned as it is.
//
// The walk needs a case whose records and artifacts nothing writes to (entries of the audit log may be added): the case lock excludes other processes, and an ingest of this process is
// refused with evidence.ErrIngestActive.
func (r *Reader) EachFull(ctx context.Context, f Filter, fn func(Full) error) error {
	v, err := r.loadedView()
	if err != nil {
		return err
	}
	rc := newRunCache()
	p := Page{Limit: eachPage}
	for {
		if id := r.c.LiveIngest(); id != "" {
			return fmt.Errorf("records: %w: %s", evidence.ErrIngestActive, id)
		}
		res, err := r.List(ctx, f, p)
		if err != nil {
			return err
		}
		if err := r.eachOf(ctx, res.Rows, v, rc, fn); err != nil {
			return err
		}
		if res.NextCursor == "" {
			return nil
		}
		p.Cursor = res.NextCursor
	}
}

// EachOf calls fn with the whole record of each of rows, in their order, each equal to what Get returns for it. It is for
// the rows of one page: the manifest and the audit log are read once for all of them. What EachFull says of memory, of
// shared pointers, of fn and of what may write to the case holds here too.
func (r *Reader) EachOf(ctx context.Context, rows []Row, fn func(Full) error) error {
	if len(rows) == 0 {
		return nil
	}
	if id := r.c.LiveIngest(); id != "" {
		return fmt.Errorf("records: %w: %s", evidence.ErrIngestActive, id)
	}
	v, err := r.loadedView()
	if err != nil {
		return err
	}
	return r.eachOf(ctx, rows, v, newRunCache(), fn)
}

// loadedView is the manifest and the audit log, read.
func (r *Reader) loadedView() (*caseView, error) {
	v, err := r.manifestView()
	if err != nil {
		return nil, fmt.Errorf("records: %w", err)
	}
	return v, v.loadAudit(r)
}

func (r *Reader) eachOf(ctx context.Context, rows []Row, v *caseView, rc *runCache, fn func(Full) error) error {
	for len(rows) > 0 {
		chunk, err := r.fullChunk(ctx, rows, rc)
		if err != nil {
			return r.integrity(err)
		}
		rows = rows[len(chunk):]
		for i := range chunk {
			if err := r.attach(&chunk[i], v); err != nil {
				return err
			}
			if err := fn(chunk[i]); err != nil {
				return err
			}
			chunk[i] = Full{} // its text is free before the next is read
		}
	}
	return nil
}

// fullChunk reads the first of rows in one read transaction, at least one, until eachBytes is passed.
func (r *Reader) fullChunk(ctx context.Context, rows []Row, rc *runCache) ([]Full, error) {
	var out []Full
	err := r.c.ReadRecordsTx(ctx, func(h evidence.ReadHandle) error {
		have, err := hasSuperseded(ctx, h)
		if err != nil {
			return err
		}
		size := 0
		for _, row := range rows {
			full, err := storedFull(ctx, h, row.ID, have, rc)
			if err != nil {
				return err
			}
			out = append(out, full)
			if size += len(full.Body) + len(full.Payload); size >= eachBytes {
				return nil
			}
		}
		return nil
	})
	return out, err
}
