package leet

import (
	"fmt"
	"strconv"
	"strings"
)

const DefaultSystemMetricSeriesName = "Default"

type MetricChartKind int

const (
	MetricChartKindLine MetricChartKind = iota
	MetricChartKindFrenchFries
)

// MetricDef represents a system metric definition needed for displaying it on a chart.
type MetricDef struct {
	Name       string
	Unit       UnitFormatter
	MinY       float64 // Default min Y value
	MaxY       float64 // Default max Y value
	Percentage bool    // Whether this is a percentage metric
	AutoRange  bool    // Whether to auto-adjust Y range based on data
	ChartKind  MetricChartKind
}

// Title returns the title to display on the metric chart.
func (md *MetricDef) Title() string {
	if md.Unit.Name() == "" {
		return md.Name
	}

	return fmt.Sprintf("%s (%s)", md.Name, md.Unit.Name())
}

// Keep both constructors out of line. Inlining them into every table entry
// adds about 145 KiB to the arm64 binary for code that runs only once.
//
//go:noinline
func percentMetric(name string) *MetricDef {
	return &MetricDef{Name: name, Unit: UnitPercent, MaxY: 100, Percentage: true}
}

//go:noinline
func autoMetric(name string, unit UnitFormatter, maxY float64) *MetricDef {
	return &MetricDef{Name: name, Unit: unit, MaxY: maxY, AutoRange: true}
}

// Most metrics can carry a shared-mode label (/l:...).
var scalarMetrics = map[string]*MetricDef{
	"cpu":                                  percentMetric("Process CPU"),
	"cpu.ecpu_percent":                     percentMetric("Apple E-cores"),
	"cpu.ecpu_freq":                        autoMetric("Apple E-cores Freq", UnitMHz, 3000),
	"cpu.pcpu_percent":                     percentMetric("Apple P-cores"),
	"cpu.pcpu_freq":                        autoMetric("Apple P-cores Freq", UnitMHz, 3000),
	"cpu.avg_temp":                         autoMetric("CPU Temp", UnitCelsius, 100),
	"cpu.powerWatts":                       autoMetric("CPU Power", UnitWatt, 500),
	"memory_percent":                       percentMetric("System Memory"),
	"memory.used":                          autoMetric("RAM Used", UnitBytes, 32),
	"memory.used_percent":                  percentMetric("RAM Used"),
	"swap.used":                            autoMetric("Swap Used", UnitBytes, 32),
	"swap.used_percent":                    percentMetric("Swap Used"),
	"proc.memory.rssMB":                    autoMetric("Process Memory", UnitMiB, 32768),
	"proc.memory.percent":                  percentMetric("Process Memory"),
	"proc.memory.availableMB":              autoMetric("Process Memory Available", UnitMiB, 32768),
	"proc.cpu.threads":                     autoMetric("Process CPU Threads", UnitScalar, 100),
	"proc.cpu.throttledPercent":            percentMetric("Process CPU Throttled"),
	"proc.memory.oomKills":                 autoMetric("Process OOM Kills", UnitScalar, 10),
	"disk.in":                              autoMetric("Disk Read Total", UnitMiB, 10000),
	"disk.out":                             autoMetric("Disk Write Total", UnitMiB, 10000),
	"network.recv":                         autoMetric("Network Rx", UnitBytes, 100),
	"network.sent":                         autoMetric("Network Tx", UnitBytes, 100),
	"network.tcpRetransmits":               autoMetric("Network TCP Retransmits", UnitScalar, 100),
	"system.powerWatts":                    autoMetric("System Power", UnitWatt, 500),
	"wandb.cpu":                            percentMetric("W&B CPU"),
	"wandb.memory.rssMB":                   autoMetric("W&B Memory", UnitMiB, 1024),
	"ane.power":                            autoMetric("Neural Engine Power", UnitWatt, 50),
	"trn.host_total_memory_usage":          autoMetric("Trainium Host Memory", UnitBytes, 32),
	"trn.neuron_device_total_memory_usage": autoMetric("Neuron Device Memory", UnitBytes, 32),
	"trn.host_memory_usage.application_memory": autoMetric(
		"Trainium Host App Memory",
		UnitBytes,
		32,
	),
	"trn.host_memory_usage.constants": autoMetric(
		"Trainium Host Constants",
		UnitBytes,
		32,
	),
	"trn.host_memory_usage.dma_buffers": autoMetric("Trainium Host DMA", UnitBytes, 32),
	"trn.host_memory_usage.tensors":     autoMetric("Trainium Host Tensors", UnitBytes, 32),
}

// Indexed metrics have a decimal device ID between the family and the field.
var deviceMetrics = map[string]map[string]*MetricDef{
	"cpu": {
		"cpu_percent": {
			Name:       "CPU Core",
			Unit:       UnitPercent,
			MaxY:       100,
			Percentage: true,
			ChartKind:  MetricChartKindFrenchFries,
		},
	},
	"gpu": {
		"gpu":                     percentMetric("GPU Utilization"),
		"temp":                    autoMetric("GPU Temp", UnitCelsius, 100),
		"freq":                    autoMetric("GPU Freq", UnitMHz, 3000),
		"memory":                  percentMetric("GPU Memory Access"),
		"memoryAllocated":         percentMetric("GPU Memory Allocated"),
		"memoryAllocatedBytes":    autoMetric("GPU Memory Allocated", UnitBytes, 32),
		"memoryUsed":              autoMetric("GPU Memory Used", UnitBytes, 32),
		"recoveryCount":           autoMetric("GPU Recovery Count", UnitScalar, 100),
		"enforcedPowerLimitWatts": autoMetric("GPU Power Limit", UnitWatt, 500),
		"powerPercent":            percentMetric("GPU Power"),
		"powerWatts":              autoMetric("GPU Power", UnitWatt, 500),
		"energyJoules":            autoMetric("GPU Energy", UnitJoule, 1000),
		"smClock":                 autoMetric("GPU SM Clock", UnitMHz, 3000),
		"graphicsClock":           autoMetric("GPU Graphics Clock", UnitMHz, 3000),
		"memoryClock":             autoMetric("GPU Memory Clock", UnitMHz, 3000),
		"correctedMemoryErrors":   autoMetric("GPU Corrected Errors", UnitScalar, 1000),
		"uncorrectedMemoryErrors": autoMetric("GPU Uncorrected Errors", UnitScalar, 100),
		"encoderUtilization":      percentMetric("GPU Encoder"),
		"smActive":                percentMetric("GPU SM Active"),
		"smOccupancy":             percentMetric("GPU SM Occupancy"),
		"pipeTensorActive":        percentMetric("GPU Tensor Pipeline"),
		"dramActive":              percentMetric("GPU DRAM Active"),
		"pipeFp64Active":          percentMetric("GPU FP64 Pipeline"),
		"pipeFp32Active":          percentMetric("GPU FP32 Pipeline"),
		"pipeFp16Active":          percentMetric("GPU FP16 Pipeline"),
		"pipeTensorHmmaActive":    percentMetric("GPU Tensor HMMA"),
		"pcieTxBytes":             autoMetric("GPU PCIe Tx", UnitBps, 32),
		"pcieRxBytes":             autoMetric("GPU PCIe Rx", UnitBps, 32),
		"nvlinkTxBytes":           autoMetric("GPU NVLink Tx", UnitBps, 100),
		"nvlinkRxBytes":           autoMetric("GPU NVLink Rx", UnitBps, 100),
	},
	"gpu.process": {
		"gpu":                     percentMetric("Process GPU"),
		"temp":                    autoMetric("Process GPU Temp", UnitCelsius, 100),
		"memory":                  percentMetric("Process GPU Memory"),
		"memoryAllocated":         percentMetric("Process GPU Memory"),
		"memoryAllocatedBytes":    autoMetric("Process GPU Memory", UnitBytes, 32),
		"memoryUsedBytes":         autoMetric("Process GPU Memory", UnitBytes, 32),
		"enforcedPowerLimitWatts": autoMetric("Process GPU Power Limit", UnitWatt, 500),
		"powerPercent":            percentMetric("Process GPU Power"),
		"powerWatts":              autoMetric("Process GPU Power", UnitWatt, 500),
	},
	"tpu": {
		"tensorcoreUtilization":  percentMetric("TPU Tensorcore Utilization"),
		"tensorcoreIdleDuration": autoMetric("TPU Tensorcore Idle Duration", UnitScalar, 100),
		"dutyCycle":              percentMetric("TPU Duty Cycle"),
		"hbmCapacityTotal":       autoMetric("TPU HBM Capacity Total", UnitBytes, 32),
		"hbmCapacityUsage":       autoMetric("TPU HBM Capacity Usage", UnitBytes, 32),
		"runtimeHbmUtilization":  percentMetric("TPU Runtime HBM Utilization"),
		"hbmMemoryUsage":         percentMetric("TPU HBM Memory Usage"),
		"iciLinkHealth":          autoMetric("TPU ICI Link Health", UnitScalar, 1),
		"throttleScore":          autoMetric("TPU Throttle Score", UnitScalar, 100),
	},
	"ipu": {
		"average board temp":        autoMetric("IPU Board Temp", UnitCelsius, 100),
		"average die temp":          autoMetric("IPU Die Temp", UnitCelsius, 100),
		"clock":                     autoMetric("IPU Clock", UnitMHz, 3000),
		"ipu power":                 autoMetric("IPU Power", UnitWatt, 500),
		"ipu utilisation (%)":       percentMetric("IPU"),
		"ipu utilisation (session)": percentMetric("IPU Session"),
	},
	"trn": {
		"neuroncore_utilization": percentMetric("Neuron Core"),
		"neuroncore_memory_usage.constants": autoMetric(
			"Neuron Constants",
			UnitBytes,
			32,
		),
		"neuroncore_memory_usage.model_code": autoMetric(
			"Neuron Model Code",
			UnitBytes,
			32,
		),
		"neuroncore_memory_usage.model_shared_scratchpad": autoMetric(
			"Neuron Scratchpad",
			UnitBytes,
			32,
		),
		"neuroncore_memory_usage.runtime_memory": autoMetric(
			"Neuron Runtime",
			UnitBytes,
			32,
		),
		"neuroncore_memory_usage.tensors": autoMetric(
			"Neuron Tensors",
			UnitBytes,
			32,
		),
	},
}

// TPU distributions have a free-form label after the field.
var tpuDistributions = map[string]*MetricDef{
	"bufferTransferLatency": autoMetric("TPU Buffer Transfer Latency", UnitScalar, 10000),
	"inboundBufferTransferLatency": autoMetric(
		"TPU Inbound Buffer Transfer Latency",
		UnitScalar,
		10000,
	),
	"hostToDeviceTransferLatency": autoMetric("TPU Host-to-Device Latency", UnitScalar, 10000),
	"deviceToHostTransferLatency": autoMetric("TPU Device-to-Host Latency", UnitScalar, 10000),
	"collectiveE2ELatency":        autoMetric("TPU Collective E2E Latency", UnitScalar, 10000),
	"hostComputeLatency":          autoMetric("TPU Host Compute Latency", UnitScalar, 10000),
	"hloExecTiming":               autoMetric("TPU HLO Exec Timing", UnitScalar, 10000),
	"grpcTcpMinRtt":               autoMetric("TPU gRPC TCP Min RTT", UnitScalar, 10000),
	"grpcTcpDeliveryRate":         autoMetric("TPU gRPC TCP Delivery Rate", UnitScalar, 10000),
	"hloQueueSize":                autoMetric("TPU HLO Queue Size", UnitScalar, 100),
}

// Derived rates and the aggregate disk gauge have no label suffix.
var unlabeledMetrics = map[string]*MetricDef{
	"disk":            percentMetric("Disk"),
	"network.recvBps": autoMetric("Network Rx", UnitBps, 100),
	"network.sentBps": autoMetric("Network Tx", UnitBps, 100),
}

var (
	diskTotals = autoMetric("Disk I/O Total", UnitMiB, 10000)
	diskRate   = autoMetric("Disk I/O", UnitBps, 100)
)

var diskMetrics = map[string]*MetricDef{
	"usagePercent": percentMetric("Disk"),
	"usageGB":      autoMetric("Disk", UnitGiB, 1000),
	"in":           diskTotals,
	"out":          diskTotals,
}

// MatchMetricDef returns the chart definition for a system metric, or nil.
func MatchMetricDef(metricName string) *MetricDef {
	name := strings.TrimPrefix(metricName, "/")
	if def := unlabeledMetrics[name]; def != nil {
		return def
	}

	family, rest, _ := strings.Cut(name, ".")
	if family == "disk" {
		return matchDiskMetric(name, rest)
	}
	if def := scalarMetrics[withoutMetricLabel(name)]; def != nil {
		return def
	}

	if family == "gpu" && strings.HasPrefix(rest, "process.") {
		family = "gpu.process"
		rest = strings.TrimPrefix(rest, "process.")
	}
	id, field, _ := strings.Cut(rest, ".")
	if field == "" {
		return nil
	}

	if family == "tpu" {
		// For distributions the middle component identifies the metric
		// and the remainder is a label, e.g. hloExecTiming.tensor_core_0.meanUs.
		if def := tpuDistributions[id]; def != nil && !strings.Contains(field, "\n") {
			return def
		}
	}

	if !isDeviceID(id) {
		return nil
	}
	return deviceMetrics[family][withoutMetricLabel(field)]
}

func matchDiskMetric(name, rest string) *MetricDef {
	// The device name can be any nonempty component, including a mount path.
	device, field, _ := strings.Cut(rest, ".")
	if device == "" {
		return nil
	}
	if def := diskMetrics[withoutMetricLabel(field)]; def != nil {
		return def
	}
	if def := scalarMetrics[withoutMetricLabel(name)]; def != nil {
		return def
	}
	if field == "readBps" || field == "writeBps" {
		return diskRate
	}
	return nil
}

// Device IDs are unsigned decimal digits, with no sign or fixed width.
func isDeviceID(id string) bool {
	for i := range len(id) {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return id != ""
}

func withoutMetricLabel(name string) string {
	base, label, _ := strings.Cut(name, "/l:")
	if label != "" && !strings.Contains(label, "\n") {
		return base
	}
	return name
}

// ExtractBaseKey extracts the base metric name for grouping.
//
// For example, "gpu.0.temp" -> "gpu.temp", "cpu.0.cpu_percent" -> "cpu.cpu_percent"
// "disk.disk4.in" -> "disk.in_out" (special case for disk I/O)
// Also handles suffixes like "/l:..." for shared mode.
func ExtractBaseKey(metricName string) string {
	// Remove suffix if present
	if idx := strings.Index(metricName, "/l:"); idx > 0 {
		metricName = metricName[:idx]
	}

	parts := strings.Split(metricName, ".")

	// Special handling for disk I/O metrics: disk.{device}.in/out -> disk.io_per_device
	if len(parts) == 3 && parts[0] == "disk" {
		switch parts[2] {
		case "in", "out":
			return "disk.io_per_device"
		case "readBps", "writeBps":
			return "disk.io_rate_per_device"
		}
	}

	// Handle patterns like "gpu.0.temp" -> "gpu.temp"
	if len(parts) >= 3 && isNumeric(parts[1]) {
		return parts[0] + "." + strings.Join(parts[2:], ".")
	}

	// Handle patterns like "gpu.process.0.temp" -> "gpu.process.temp"
	if len(parts) >= 4 && parts[1] == "process" && isNumeric(parts[2]) {
		return parts[0] + "." + parts[1] + "." + strings.Join(parts[3:], ".")
	}

	// Handle TPU non-per-device patterns like
	// "tpu.hloExecTiming.tensor_core_0.meanUs" -> "tpu.hloExecTiming"
	// "tpu.hloQueueSize.tensor_core_0" -> "tpu.hloQueueSize"
	if len(parts) >= 3 && parts[0] == "tpu" && !isNumeric(parts[1]) {
		return parts[0] + "." + parts[1]
	}

	return metricName
}

// ExtractSeriesName extracts the series identifier from a metric name
// e.g., "gpu.0.temp" -> "GPU 0", "disk.disk4.in" -> "disk4 in"
func ExtractSeriesName(metricName string) string {
	// Remove suffix if present
	if idx := strings.Index(metricName, "/l:"); idx > 0 {
		metricName = metricName[:idx]
	}

	parts := strings.Split(metricName, ".")

	// Handle disk I/O patterns like "disk.disk4.in", "disk.nvme0n1.writeBps"
	if len(parts) == 3 && parts[0] == "disk" {
		switch parts[2] {
		case "in", "readBps":
			return parts[1] + " read"
		case "out", "writeBps":
			return parts[1] + " write"
		}
	}

	// Handle patterns like "gpu.0.temp"
	if len(parts) >= 3 && isNumeric(parts[1]) {
		prefix := strings.ToUpper(parts[0])
		index := parts[1]
		return prefix + " " + index
	}

	// Handle patterns like "gpu.process.0.temp"
	if len(parts) >= 4 && parts[1] == "process" && isNumeric(parts[2]) {
		prefix := strings.ToUpper(parts[0])
		index := parts[2]
		return prefix + " Process " + index
	}

	// Handle patterns like "cpu.0.cpu_percent"
	if len(parts) >= 3 && parts[0] == "cpu" && isNumeric(parts[1]) {
		return "Core " + parts[1]
	}

	// Handle TPU non-per-device patterns like
	// "tpu.hloExecTiming.tensor_core_0.meanUs" -> "tensor_core_0 meanUs"
	// "tpu.hloQueueSize.tensor_core_0" -> "tensor_core_0"
	if len(parts) >= 3 && parts[0] == "tpu" && !isNumeric(parts[1]) {
		return strings.Join(parts[2:], " ")
	}

	// For non-indexed metrics, return a default series name
	return DefaultSystemMetricSeriesName
}

// isNumeric checks if a string is a number.
func isNumeric(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}
