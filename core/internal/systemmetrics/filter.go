package systemmetrics

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// Filter selects measurements for one subscriber. It only has rules for
// measurements and their ancestors, leaving identities and timing alone.
type Filter map[protoreflect.FieldNumber]fieldRule

type fieldRule struct {
	children      Filter
	keep          map[spb.AcceleratorType]bool
	distributions map[spb.TpuRuntimeMetrics_DistributionKind]bool
}

// NewFilter resolves paths, OpenTelemetry names and their dotted wildcards
// once per run. A drop overrides any keep. An empty keep selects nothing.
// The default (keep "*" and drop nothing) returns a nil filter.
func NewFilter(keep, drop []string) (Filter, error) {
	if len(drop) == 0 && slices.Equal(keep, []string{"*"}) {
		return nil, nil
	}
	s := selectors{keep: keep, drop: drop, matched: make(map[string]bool)}
	filter := s.compile((&spb.SystemMetricsSample{}).ProtoReflect().Descriptor(), "")
	for _, pattern := range slices.Concat(keep, drop) {
		if !s.matched[pattern] {
			return nil, fmt.Errorf("unknown system metric selector %q", pattern)
		}
	}
	if len(drop) == 0 && slices.Contains(keep, "*") {
		return nil, nil
	}
	return filter, nil
}

type selectors struct {
	keep, drop []string
	matched    map[string]bool
}

func (s selectors) compile(md protoreflect.MessageDescriptor, prefix string) Filter {
	filter := Filter{}
	fields := md.Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		path := prefix + string(fd.Name())
		var rule fieldRule
		info := metricInfo(fd)
		switch {
		case path == "host.cpu.cores", path == "host.load", path == "host.uptime_s":
			// Run subscriptions never request host details. Leave a rule
			// that clears these fields without matching any selectors.
		case path == "tpu_runtime.distributions":
			// Each kind names a measurement. Its percentiles stay together.
			rule.distributions = make(map[spb.TpuRuntimeMetrics_DistributionKind]bool)
			for n := range spb.TpuRuntimeMetrics_DistributionKind_name {
				kind := spb.TpuRuntimeMetrics_DistributionKind(n)
				rule.distributions[kind] = s.allows(path, distributionInfo(kind), 0)
			}
		case info != nil:
			rule.keep = make(map[spb.AcceleratorType]bool)
			for n := range spb.AcceleratorType_name {
				device := spb.AcceleratorType(n)
				rule.keep[device] = s.allows(path, info, device)
			}
		case fd.Message() != nil:
			rule.children = s.compile(fd.Message(), path+".")
			if len(rule.children) == 0 {
				continue
			}
		default:
			continue
		}
		filter[fd.Number()] = rule
	}
	return filter
}

func (s selectors) allows(path string, info *spb.MetricInfo, device spb.AcceleratorType) bool {
	// Visit every selector in both lists, even redundant ones, to validate them.
	matches := func(patterns []string) bool {
		found := false
		for _, p := range patterns {
			if matchesSelector(p, path, info, device) {
				s.matched[p] = true
				found = true
			}
		}
		return found
	}
	keep, drop := matches(s.keep), matches(s.drop)
	return keep && !drop
}

// Bare paths select subtrees. Bare OpenTelemetry names are exact and
// apply only to the accelerator types listed for that name.
func matchesSelector(p, path string, info *spb.MetricInfo, device spb.AcceleratorType) bool {
	prefix, glob := strings.CutSuffix(p, ".*")
	if p == "*" || p == path || strings.HasPrefix(path, prefix+".") {
		return true
	}
	for _, name := range info.GetNames() {
		if len(name.AcceleratorType) != 0 && !slices.Contains(name.AcceleratorType, device) {
			continue
		}
		if p == name.Name || glob && strings.HasPrefix(name.Name, prefix+".") {
			return true
		}
	}
	return false
}

// Apply filters the subscriber's own sample in place and reports whether
// any measurement remains. A nil filter passes samples through unchanged.
func (f Filter) Apply(sample *spb.SystemMetricsSample) bool {
	return sample != nil && (f == nil || f.apply(sample.ProtoReflect(), 0))
}

func (f Filter) apply(m protoreflect.Message, device spb.AcceleratorType) (kept bool) {
	if acc, ok := m.Interface().(*spb.AcceleratorMetrics); ok {
		device = acc.GetType()
	}
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		rule, ok := f[fd.Number()]
		if !ok {
			return true
		}

		var keep bool
		switch {
		case rule.distributions != nil:
			tpu := m.Interface().(*spb.TpuRuntimeMetrics)
			tpu.Distributions = slices.DeleteFunc(tpu.Distributions, rule.dropDistribution)
			keep = len(tpu.Distributions) > 0
		case rule.children == nil:
			keep = rule.keep[device]
		case fd.IsList():
			devices := fd.FullName() == "wandb_internal.SystemMetricsSample.accelerators"
			keep = rule.children.applyList(v.List(), device, devices)
		default:
			keep = rule.children.apply(v.Message(), device)
		}
		if !keep {
			m.Clear(fd)
		}
		kept = kept || keep
		return true
	})
	return kept
}

func (r fieldRule) dropDistribution(d *spb.TpuRuntimeMetrics_Distribution) bool {
	// libtpu can report a row with no supported statistics.
	return d == nil || !r.distributions[d.Kind] ||
		d.Mean == nil && d.P50 == nil && d.P90 == nil &&
			d.P95 == nil && d.P99 == nil && d.P999 == nil
}

// Drop empty entries in place, preserving source order for the legacy
// renderer. If any accelerator reading survives, retain the whole device
// topology, including MIG partitions, their parents and bindings.
func (f Filter) applyList(list protoreflect.List, device spb.AcceleratorType, devices bool) bool {
	n := 0
	for i := range list.Len() {
		entry := list.Get(i)
		if f.apply(entry.Message(), device) {
			if !devices && i != n {
				list.Set(n, entry)
			}
			n++
		}
	}
	if !devices {
		list.Truncate(n)
	}
	return n > 0
}
