package metricsbatch

import (
	"bytes"
	"errors"

	"github.com/wandb/simplejsonext"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

// AppendJSON appends r as a single extended-JSON object line to buf.
// Error messages contain no metric keys or values.
func (r *Row) AppendJSON(buf *bytes.Buffer) error {
	emit := simplejsonext.NewEmitter(buf)
	buf.WriteByte('{')
	first := true

	if r.hasStep {
		if err := emit.Emit(seqKey); err != nil {
			return errors.New("metricsbatch: failed to render key")
		}
		buf.WriteByte(':')
		if err := emit.Emit(r.step); err != nil {
			return errors.New("metricsbatch: failed to render sequence value")
		}
		first = false
	}

	for i := range r.cells {
		if !first {
			buf.WriteByte(',')
		}
		first = false
		c := &r.cells[i]
		if err := emit.Emit(c.key); err != nil {
			return errors.New("metricsbatch: failed to render key")
		}
		buf.WriteByte(':')
		if err := c.emitValue(buf, emit); err != nil {
			return err
		}
	}

	buf.WriteByte('}')
	return nil
}

func (c *cell) emitValue(buf *bytes.Buffer, emit simplejsonext.Emitter) error {
	switch c.kind {
	case filestreamv1.MetricsBatch_KIND_NULL:
		buf.WriteString("null")
	case filestreamv1.MetricsBatch_KIND_FLOAT:
		return emitScalar(emit, c.float)
	case filestreamv1.MetricsBatch_KIND_INT:
		return emitScalar(emit, c.int)
	case filestreamv1.MetricsBatch_KIND_BOOL:
		return emitScalar(emit, c.bool)
	case filestreamv1.MetricsBatch_KIND_STRING:
		return emitScalar(emit, c.text)
	case filestreamv1.MetricsBatch_KIND_JSON:
		buf.WriteString(c.text)
	default:
		return errors.New("metricsbatch: unknown cell kind")
	}
	return nil
}

func emitScalar[T any](emit simplejsonext.Emitter, v T) error {
	if err := emit.Emit(v); err != nil {
		return errors.New("metricsbatch: failed to render value")
	}
	return nil
}
