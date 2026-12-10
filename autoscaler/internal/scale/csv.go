package scale

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"os"
)

// CSVRecorder appends rows to a local scaling.csv and, after each tick, hands the whole file
// to Upload (the S3 copy tools/collect.py reads on AWS, where the task's disk is lost when it
// stops). The file is small: about 150 bytes per pool per 10 s tick.
type CSVRecorder struct {
	Path   string                                    // local file; "" keeps rows in memory only
	Upload func(ctx context.Context, b []byte) error // nil: local file only

	buf   bytes.Buffer
	dirty bool
}

func (r *CSVRecorder) Record(row Row) error {
	var line bytes.Buffer
	w := csv.NewWriter(&line)
	if r.buf.Len() == 0 {
		_ = w.Write(Columns)
	}
	_ = w.Write(row.Cells())
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}
	first := r.buf.Len() == 0
	r.buf.Write(line.Bytes())
	r.dirty = true
	if r.Path == "" {
		return nil
	}
	// The first row truncates: a restarted process starts a new file, like its new S3 key.
	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if first {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(r.Path, flags, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(line.Bytes()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (r *CSVRecorder) Flush(ctx context.Context) error {
	if r.Upload == nil || !r.dirty {
		return nil
	}
	if err := r.Upload(ctx, r.buf.Bytes()); err != nil {
		return fmt.Errorf("upload scaling.csv: %w", err)
	}
	r.dirty = false
	return nil
}

// Bytes is everything recorded so far, header included.
func (r *CSVRecorder) Bytes() []byte { return r.buf.Bytes() }
