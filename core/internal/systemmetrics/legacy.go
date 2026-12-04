// Package systemmetrics renders typed system metrics records as the legacy
// string-keyed StatsRecord.
//
// The keys come from the MetricInfo options in
// wandb/proto/wandb_system_metrics.proto, which stays the only catalog of
// system metrics and their legacy keys.
package systemmetrics

import (
	"maps"
	"math"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// Items renders the legacy items of a record: keys without the "system."
// prefix and the writer label, and values in the legacy units.
//
// Accelerators with a host get "/l:<host>" after their keys, and fields
// marked legacy_process_copy are repeated under gpu.process.<index>.* for
// devices the monitored process uses.
func Items(rec *spb.SystemMetricsSample) []*spb.StatsItem {
	if rec == nil {
		return nil
	}

	var items []*spb.StatsItem
	walk(rec.ProtoReflect(), scope{}, &items)
	tpuDistributionItems(rec.GetTpuRuntime(), &items)
	return items
}

// StatsRecord returns the legacy StatsRecord for a symon response: the items
// symon still sends as strings, followed by the items rendered from its typed
// sample. Without a typed sample, that is the response's own record.
//
// It returns nil when the response has no metrics.
func StatsRecord(response *spb.SubscribeResponse) *spb.StatsRecord {
	stats := response.GetRecord().GetStats()
	sample := response.GetSample()
	if sample == nil {
		return stats
	}

	merged := &spb.StatsRecord{
		StatsType: spb.StatsRecord_SYSTEM,
		Timestamp: sample.GetTimestamp(),
	}
	if stats != nil {
		merged.Timestamp = stats.GetTimestamp()
		merged.Item = append(merged.Item, stats.GetItem()...)
	}
	merged.Item = append(merged.Item, Items(sample)...)
	if len(merged.Item) == 0 {
		return nil
	}
	return merged
}

// LegacyStats returns the legacy form of a stats record: the record itself
// when it has items or no typed sample, else the items rendered from the
// sample, with the writer's label after every key.
func LegacyStats(stats *spb.StatsRecord) *spb.StatsRecord {
	rec := stats.GetSample()
	if len(stats.GetItem()) > 0 || rec == nil {
		return stats
	}

	items := Items(rec)
	if label := rec.GetWriter().GetLabel(); label != "" {
		for _, item := range items {
			item.Key += "/l:" + label
		}
	}
	return &spb.StatsRecord{
		StatsType: spb.StatsRecord_SYSTEM,
		Timestamp: stats.GetTimestamp(),
		Item:      items,
	}
}

// scope carries what a field needs from its enclosing messages: the
// accelerator type and source that select a template, the host suffix,
// whether the monitored process uses the device, and the placeholders.
type scope struct {
	accel  spb.AcceleratorType
	source string
	host   string
	inUse  bool
	vars   map[string]string
}

// child derives the scope of a message from its parent's and the message's
// own identity fields.
func (s scope) child(m protoreflect.Message) scope {
	c := s
	c.vars = make(map[string]string, len(s.vars)+4)
	maps.Copy(c.vars, s.vars)

	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.IsList() || fd.Kind() == protoreflect.MessageKind || metricInfo(fd) != nil {
			continue
		}
		v := m.Get(fd)
		switch fd.Name() {
		case "index", "series":
			c.vars[string(fd.Name())] = strconv.FormatUint(v.Uint(), 10)
		case "path", "device", "label", "name":
			c.vars[string(fd.Name())] = v.String()
		case "source":
			c.vars["source"] = v.String()
			c.source = v.String()
		case "type":
			c.accel = spb.AcceleratorType(v.Enum())
		case "host":
			c.host = v.String()
		case "binding":
			c.inUse = spb.Binding(v.Enum()) == spb.Binding_PROCESS
		}
	}
	return c
}

// walk appends the legacy items of every populated field that has a
// MetricInfo option.
func walk(m protoreflect.Message, parent scope, items *[]*spb.StatsItem) {
	s := parent.child(m)
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsMap(): // no measured field is in a map
		case fd.IsList() && fd.Kind() == protoreflect.MessageKind:
			list := v.List()
			for i := range list.Len() {
				walk(list.Get(i).Message(), s, items)
			}
		case fd.Kind() == protoreflect.MessageKind:
			walk(v.Message(), s, items)
		default:
			if info := metricInfo(fd); info != nil {
				s.render(info, fd, v, items)
			}
		}
		return true
	})
}

// render appends a field's legacy item and, for a device the monitored
// process uses, its gpu.process copy.
func (s scope) render(
	info *spb.MetricInfo,
	fd protoreflect.FieldDescriptor,
	v protoreflect.Value,
	items *[]*spb.StatsItem,
) {
	lk := pickLegacy(info.GetLegacy(), s.accel, s.source)
	if lk == nil {
		return
	}

	// An integer field renders as an integer unless its unit is converted.
	var value float64
	format := byte('g')
	switch fd.Kind() {
	case protoreflect.DoubleKind:
		value = v.Float()
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind:
		value, format = float64(v.Uint()), 'f'
	default:
		return // no measured field has another kind
	}
	if unit := lk.GetUnit(); unit != "" && unit != info.GetUnit() {
		value, format = scale(value, unitScale(info.GetUnit(), unit)), 'g'
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	valueJSON := strconv.FormatFloat(value, format, -1, 64)

	*items = append(*items, &spb.StatsItem{
		Key:       s.expand(lk.GetTemplate()),
		ValueJson: valueJSON,
	})
	if rest, ok := strings.CutPrefix(lk.GetTemplate(), "gpu.{index}."); ok &&
		info.GetLegacyProcessCopy() && s.inUse {
		*items = append(*items, &spb.StatsItem{
			Key:       s.expand("gpu.process.{index}." + rest),
			ValueJson: valueJSON,
		})
	}
}

// expand fills a template's placeholders and appends the host suffix.
func (s scope) expand(template string) string {
	pairs := make([]string, 0, 2*len(s.vars))
	for name, value := range s.vars {
		pairs = append(pairs, "{"+name+"}", value)
	}
	// One pass, so a value that looks like a placeholder stays as it is.
	key := strings.NewReplacer(pairs...).Replace(template)
	if s.host != "" {
		key += "/l:" + s.host
	}
	return key
}

// pickLegacy selects the most specific template for an accelerator type and
// source: one naming both beats one naming the type, which beats one naming
// the source, which beats one naming neither. Templates naming another type
// or source never match.
func pickLegacy(
	entries []*spb.LegacyKey,
	accel spb.AcceleratorType,
	source string,
) *spb.LegacyKey {
	var best *spb.LegacyKey
	bestScore := -1
	for _, e := range entries {
		score := 0
		if t := e.GetAcceleratorType(); t != spb.AcceleratorType_ACCELERATOR_UNSPECIFIED {
			if t != accel {
				continue
			}
			score += 2
		}
		if src := e.GetSource(); src != "" {
			if src != source {
				continue
			}
			score++
		}
		if score > bestScore {
			best, bestScore = e, score
		}
	}
	return best
}

// unitScale returns the factor from a field's unit to its legacy unit.
func unitScale(from, to string) float64 {
	switch from + ">" + to {
	case "By>MiBy":
		return 1.0 / (1 << 20)
	case "By>GiBy":
		return 1.0 / (1 << 30)
	case "J>mJ":
		return 1000
	case "1>%":
		return 100
	case "Hz>MHz", "bit/s>Mbit/s":
		return 1e-6
	case "s>us":
		return 1e6
	default:
		return 1
	}
}

// scale converts a value to its legacy unit, rounded to 15 significant
// digits so that 0.07 renders as 7 percent rather than 7.000000000000001.
func scale(value, factor float64) float64 {
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(value*factor, 'g', 15, 64), 64)
	return rounded
}

func metricInfo(fd protoreflect.FieldDescriptor) *spb.MetricInfo {
	info, _ := proto.GetExtension(fd.Options(), spb.E_Metric).(*spb.MetricInfo)
	return info
}

// tpuStatSuffix is the unit suffix of a TPU distribution's legacy keys.
var tpuStatSuffix = map[string]string{"us": "Us", "Mbit/s": "Mbps"}

// tpuDistributionItems appends the legacy items of the TPU runtime
// distributions: <template>[.<label>].<stat><unit suffix>.
func tpuDistributionItems(tr *spb.TpuRuntimeMetrics, items *[]*spb.StatsItem) {
	for _, d := range tr.GetDistributions() {
		info := distributionInfo(d.GetKind())
		if len(info.GetLegacy()) == 0 {
			continue
		}
		lk := info.GetLegacy()[0]
		factor := unitScale(info.GetUnit(), lk.GetUnit())
		base := lk.GetTemplate()
		if d.GetLabel() != "" {
			base += "." + d.GetLabel()
		}
		stats := []struct {
			name  string
			value *float64
		}{
			{"mean", d.Mean}, {"p50", d.P50}, {"p90", d.P90},
			{"p95", d.P95}, {"p99", d.P99}, {"p999", d.P999},
		}
		for _, stat := range stats {
			if stat.value == nil {
				continue
			}
			value := scale(*stat.value, factor)
			if math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}
			*items = append(*items, &spb.StatsItem{
				Key:       base + "." + stat.name + tpuStatSuffix[lk.GetUnit()],
				ValueJson: strconv.FormatFloat(value, 'g', -1, 64),
			})
		}
	}
}

func distributionInfo(kind spb.TpuRuntimeMetrics_DistributionKind) *spb.MetricInfo {
	value := kind.Descriptor().Values().ByNumber(kind.Number())
	if value == nil {
		return nil
	}
	info, _ := proto.GetExtension(value.Options(), spb.E_Distribution).(*spb.MetricInfo)
	return info
}
