package metricsbatch

import (
	"bytes"
	"errors"

	"github.com/wandb/simplejsonext"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

// ForEachJSONL renders each row of batch as a compact extended-JSON object
// line, with seq_key first (when present) followed by cells in row order, and
// passes each line to fn. Stops and returns on the first error.
//
// Error messages contain no metric keys or values.
func ForEachJSONL(batch *filestreamv1.MetricsBatch, fn func(line string) error) error {
	if batch == nil || len(batch.RowEnds) == 0 {
		return nil
	}
	if len(batch.CellKeys) != len(batch.CellKinds) {
		return errors.New("metricsbatch: cell_keys and cell_kinds length mismatch")
	}
	if len(batch.HasSeq) > 0 &&
		(len(batch.HasSeq) != len(batch.RowEnds) || len(batch.Seqs) != len(batch.RowEnds)) {
		return errors.New("metricsbatch: sequence columns length mismatch")
	}
	stepKey := batch.SeqKey
	if stepKey == "" {
		stepKey = seqKey
	}

	var buf bytes.Buffer
	r := jsonRenderer{batch: batch, buf: &buf, emit: simplejsonext.NewEmitter(&buf)}

	var start uint32
	for rowIdx, end := range batch.RowEnds {
		if end < start || int(end) > len(batch.CellKinds) {
			return errors.New("metricsbatch: invalid row_ends")
		}
		if err := r.renderRow(rowIdx, stepKey, start, end); err != nil {
			return err
		}
		if err := fn(buf.String()); err != nil {
			return err
		}
		start = end
	}
	return nil
}

// RenderJSONL renders every row of batch as a compact extended-JSON object
// line, with seq_key first (when present) followed by cells in row order.
//
// Error messages contain no metric keys or values.
func RenderJSONL(batch *filestreamv1.MetricsBatch) ([]string, error) {
	if batch == nil || len(batch.RowEnds) == 0 {
		return nil, nil
	}
	lines := make([]string, 0, len(batch.RowEnds))
	err := ForEachJSONL(batch, func(line string) error {
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return lines, nil
}

type jsonRenderer struct {
	batch *filestreamv1.MetricsBatch
	buf   *bytes.Buffer
	emit  simplejsonext.Emitter

	floatIdx, intIdx, boolIdx, stringIdx, jsonIdx int
}

func (r *jsonRenderer) renderRow(rowIdx int, stepKey string, start, end uint32) error {
	r.buf.Reset()
	r.buf.WriteByte('{')
	first := true

	if len(r.batch.HasSeq) > 0 && r.batch.HasSeq[rowIdx] {
		if err := r.writeKey(stepKey); err != nil {
			return err
		}
		if err := r.emit.Emit(r.batch.Seqs[rowIdx]); err != nil {
			return errors.New("metricsbatch: failed to render sequence value")
		}
		first = false
	}

	for j := start; j < end; j++ {
		keyID := r.batch.CellKeys[j]
		if int(keyID) >= len(r.batch.Keys) {
			return errors.New("metricsbatch: key index out of range")
		}
		if !first {
			r.buf.WriteByte(',')
		}
		first = false

		if err := r.writeKey(r.batch.Keys[keyID]); err != nil {
			return err
		}
		if err := r.writeValue(r.batch.CellKinds[j]); err != nil {
			return err
		}
	}

	r.buf.WriteByte('}')
	return nil
}

func (r *jsonRenderer) writeKey(key string) error {
	if err := r.emit.Emit(key); err != nil {
		return errors.New("metricsbatch: failed to render key")
	}
	r.buf.WriteByte(':')
	return nil
}

func (r *jsonRenderer) writeValue(kind filestreamv1.MetricsBatch_Kind) error {
	switch kind {
	case filestreamv1.MetricsBatch_KIND_NULL:
		r.buf.WriteString("null")
		return nil
	case filestreamv1.MetricsBatch_KIND_FLOAT:
		return emitNext(r.emit, r.batch.Floats, &r.floatIdx)
	case filestreamv1.MetricsBatch_KIND_INT:
		return emitNext(r.emit, r.batch.Ints, &r.intIdx)
	case filestreamv1.MetricsBatch_KIND_BOOL:
		return emitNext(r.emit, r.batch.Bools, &r.boolIdx)
	case filestreamv1.MetricsBatch_KIND_STRING:
		return emitNext(r.emit, r.batch.Strings, &r.stringIdx)
	case filestreamv1.MetricsBatch_KIND_JSON:
		if r.jsonIdx >= len(r.batch.Jsons) {
			return errors.New("metricsbatch: missing payload value")
		}
		r.buf.WriteString(r.batch.Jsons[r.jsonIdx])
		r.jsonIdx++
		return nil
	default:
		return errors.New("metricsbatch: unknown cell kind")
	}
}

func emitNext[T any](emit simplejsonext.Emitter, vals []T, idx *int) error {
	if *idx >= len(vals) {
		return errors.New("metricsbatch: missing payload value")
	}
	v := vals[*idx]
	*idx++
	if err := emit.Emit(v); err != nil {
		return errors.New("metricsbatch: failed to render value")
	}
	return nil
}
