package metricsbatch

import (
	"bytes"
	"errors"

	"github.com/wandb/simplejsonext"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

// RenderJSONL renders every row of batch as a compact extended-JSON object
// line, with seq_key first (when present) followed by cells in row order.
//
// Error messages contain no metric keys or values.
func RenderJSONL(batch *filestreamv1.MetricsBatch) ([]string, error) {
	if batch == nil || len(batch.RowEnds) == 0 {
		return nil, nil
	}
	if len(batch.CellKeys) != len(batch.CellKinds) {
		return nil, errors.New("metricsbatch: cell_keys and cell_kinds length mismatch")
	}
	if len(batch.HasSeq) > 0 &&
		(len(batch.HasSeq) != len(batch.RowEnds) || len(batch.Seqs) != len(batch.RowEnds)) {
		return nil, errors.New("metricsbatch: sequence columns length mismatch")
	}
	stepKey := batch.SeqKey
	if stepKey == "" {
		stepKey = seqKey
	}

	var buf bytes.Buffer
	r := jsonRenderer{batch: batch, buf: &buf, emit: simplejsonext.NewEmitter(&buf)}
	lines := make([]string, len(batch.RowEnds))

	var start uint32
	for rowIdx, end := range batch.RowEnds {
		if end < start || int(end) > len(batch.CellKinds) {
			return nil, errors.New("metricsbatch: invalid row_ends")
		}
		if err := r.renderRow(rowIdx, stepKey, start, end); err != nil {
			return nil, err
		}
		lines[rowIdx] = buf.String()
		start = end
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
		if r.floatIdx >= len(r.batch.Floats) {
			return errors.New("metricsbatch: missing float value")
		}
		v := r.batch.Floats[r.floatIdx]
		r.floatIdx++
		if err := r.emit.Emit(v); err != nil {
			return errors.New("metricsbatch: failed to render float")
		}
		return nil
	case filestreamv1.MetricsBatch_KIND_INT:
		if r.intIdx >= len(r.batch.Ints) {
			return errors.New("metricsbatch: missing int value")
		}
		v := r.batch.Ints[r.intIdx]
		r.intIdx++
		if err := r.emit.Emit(v); err != nil {
			return errors.New("metricsbatch: failed to render int")
		}
		return nil
	case filestreamv1.MetricsBatch_KIND_BOOL:
		if r.boolIdx >= len(r.batch.Bools) {
			return errors.New("metricsbatch: missing bool value")
		}
		v := r.batch.Bools[r.boolIdx]
		r.boolIdx++
		if err := r.emit.Emit(v); err != nil {
			return errors.New("metricsbatch: failed to render bool")
		}
		return nil
	case filestreamv1.MetricsBatch_KIND_STRING:
		if r.stringIdx >= len(r.batch.Strings) {
			return errors.New("metricsbatch: missing string value")
		}
		v := r.batch.Strings[r.stringIdx]
		r.stringIdx++
		if err := r.emit.Emit(v); err != nil {
			return errors.New("metricsbatch: failed to render string")
		}
		return nil
	case filestreamv1.MetricsBatch_KIND_JSON:
		if r.jsonIdx >= len(r.batch.Jsons) {
			return errors.New("metricsbatch: missing json value")
		}
		r.buf.WriteString(r.batch.Jsons[r.jsonIdx])
		r.jsonIdx++
		return nil
	default:
		return errors.New("metricsbatch: unknown cell kind")
	}
}
