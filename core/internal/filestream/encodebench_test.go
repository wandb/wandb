package filestream

import (
	"encoding/json"
	"flag"
	"runtime"
	"runtime/metrics"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

var encodePeak = flag.Bool("encodebench.peak", false, "sample peak heap separately from benchmem")

var encodeSizes = []int{encodeSmall, 1_000_000, 5_000_000}

type encodeFormat struct {
	name        string
	typed, json bool
}

var encodeFormats = []encodeFormat{
	{name: "jsonl", json: true},
	{name: "proto+v1", typed: true},
}

func BenchmarkEncode(b *testing.B) {
	for _, workload := range encodeWorkloads {
		for _, cells := range encodeSizes {
			for _, format := range encodeFormats {
				b.Run(workload.name+"/"+strconv.Itoa(cells)+"/"+format.name, func(b *testing.B) {
					benchmarkEncodeCase(b, workload, cells, format)
				})
			}
		}
	}
}

func benchmarkEncodeCase(b *testing.B, workload encodeWorkload, cells int, format encodeFormat) {
	records := emittedRecords(b, workload.records(b, cells), format)
	var sample func()
	if *encodePeak {
		runtime.GC()
		var finish func() uint64
		sample, finish = sampleEncodeHeap()
		defer func() { b.ReportMetric(float64(finish()), "peak-heap-B") }()
	}
	var bytes int
	for b.Loop() {
		bytes = encodeHistory(b, records, format.typed, defaultMaxRequestSizeBytes, func([]byte) {
			if sample != nil {
				sample()
			}
		})
	}
	b.ReportMetric(float64(bytes), "wire-B/op")
}

func readHistory(tb testing.TB, record *spb.HistoryRecord) *runhistory.RunHistory {
	tb.Helper()
	history := runhistory.New()
	var counts filestreamstats.HistoryReadCounts
	for _, item := range record.GetItem() {
		if err := history.SetFromRecord(item); err != nil {
			tb.Fatal("could not read history item")
		}
		counts.Add(item)
	}
	runtime.KeepAlive(counts)
	return history
}

func emitHistory(
	tb testing.TB,
	history *runhistory.RunHistory,
	format encodeFormat,
) *spb.HistoryRecord {
	tb.Helper()
	items, err := history.ToRecords(format.typed, format.json)
	if err != nil {
		tb.Fatal("could not emit history record")
	}
	return &spb.HistoryRecord{Item: items}
}

func emittedRecords(
	tb testing.TB,
	records []*spb.HistoryRecord,
	format encodeFormat,
) []*spb.HistoryRecord {
	tb.Helper()
	for i, record := range records {
		records[i] = emitHistory(tb, readHistory(tb, record), format)
	}
	return records
}

func encodeHistory(
	tb testing.TB, records []*spb.HistoryRecord, typed bool, requestBytes int,
	consume func([]byte),
) int {
	tb.Helper()
	fs := fileStream{typedHistoryEnabled: typed}
	var bytes int
	drainHistory(tb, records, typed, requestBytes, func(request *FileStreamRequestJSON) {
		body, _, err := fs.marshalRequest(request)
		if err != nil {
			tb.Fatal("could not marshal filestream request")
		}
		bytes += len(body)
		consume(body)
	})
	return bytes
}

func drainHistory(
	tb testing.TB, records []*spb.HistoryRecord, typed bool, requestBytes int,
	consume func(*FileStreamRequestJSON),
) {
	tb.Helper()
	state := FileStreamState{MaxRequestSizeBytes: requestBytes}
	buffer := &FileStreamRequest{}
	ctx := UpdateContext{
		Settings: settings.New(), typedHistory: typed,
		MakeRequest: func(next *FileStreamRequest) { state.merge(buffer, next) },
	}

	sampler := runhistory.NewRunHistorySampler()
	for _, record := range records {
		row := readHistory(tb, record)
		sampler.SampleNext(row)
		update := HistoryUpdate{Row: row, Cells: len(record.GetItem())}
		if err := update.Apply(ctx); err != nil {
			tb.Fatal("could not apply history update")
		}
	}

	for more := true; more; {
		var request *FileStreamRequestJSON
		request, more = state.Pop(buffer, nil, nil)
		consume(request)
	}
	if state.HistoryLineNum != len(records) {
		tb.Fatalf("popped %d rows, want %d", state.HistoryLineNum, len(records))
	}
	runtime.KeepAlive(records)
}

func sampleEncodeHeap() (sample func(), finish func() uint64) {
	var mu sync.Mutex
	var peak uint64
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	sample = func() {
		mu.Lock()
		defer mu.Unlock()
		metrics.Read(samples)
		peak = max(peak, samples[0].Value.Uint64())
	}
	sample()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				sample()
			case <-stop:
				return
			}
		}
	}()
	return sample, func() uint64 {
		close(stop)
		<-done
		return peak
	}
}

func TestEncodeBenchmark(t *testing.T) {
	for _, workload := range encodeWorkloads {
		t.Run(workload.name, func(t *testing.T) {
			for _, format := range encodeFormats {
				t.Run(format.name, func(t *testing.T) {
					records := emittedRecords(t, workload.records(t, encodeSmall), format)
					var rows int
					encodeHistory(t, records, format.typed, 64<<10, func(body []byte) {
						rows += decodedHistoryRows(t, body, format.typed, rows)
					})
					if rows != len(records) {
						t.Fatalf("decoded %d rows, want %d", rows, len(records))
					}
				})
			}
		})
	}
}

func decodedHistoryRows(t *testing.T, body []byte, typed bool, offset int) int {
	t.Helper()
	if typed {
		var request filestreamv1.FileStreamUpload
		if err := proto.Unmarshal(body, &request); err != nil {
			t.Fatal("could not decode typed request")
		}
		history := request.GetHistory()
		rows := len(history.GetBatch().GetRowEnds())
		if history.GetOffset() != int64(offset) || history.GetRowCount() != int64(rows) {
			t.Fatal("typed request has inconsistent history offset or row count")
		}
		return rows
	}
	var request FileStreamRequestJSON
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatal("could not decode JSONL request")
	}
	history := request.Files[HistoryFileName]
	if history.Offset != offset {
		t.Fatal("JSONL request has inconsistent history offset")
	}
	for _, line := range history.Content {
		if _, err := simplejsonext.UnmarshalString(line); err != nil {
			t.Fatal("could not decode JSONL history row")
		}
	}
	return len(history.Content)
}
