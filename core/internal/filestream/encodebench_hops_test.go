package filestream

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/transactionlog"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

var encodeSegments = []string{
	filestreamstats.SegmentHandlerIngest,
	filestreamstats.SegmentHandlerEmit,
	filestreamstats.SegmentTxLogMarshal,
	filestreamstats.SegmentUploadIngest,
	filestreamstats.SegmentUploadRender,
	filestreamstats.SegmentRequestMarshal,
	filestreamstats.SegmentRequestCompress,
}

func BenchmarkEncodeHops(b *testing.B) {
	for _, segment := range encodeSegments {
		for _, cells := range []int{encodeSmall, 100_000, 1_000_000} {
			for _, format := range encodeHopFormats {
				b.Run(segment+"/"+strconv.Itoa(cells)+"/"+format.name, func(b *testing.B) {
					run := encodeHop(b, segment, cells, format)
					for b.Loop() {
						run()
					}
				})
			}
		}
	}
}

func TestEncodeHops(t *testing.T) {
	for _, segment := range encodeSegments {
		t.Run(segment, func(t *testing.T) {
			for _, format := range encodeHopFormats {
				t.Run(format.name, func(t *testing.T) {
					encodeHop(t, segment, encodeSmall, format)()
				})
			}
		})
	}
}

var encodeHopFormats = append(encodeFormats, encodeFormat{
	name: "proto+v1-dual-write", typed: true, json: true,
})

func encodeHop(tb testing.TB, segment string, cells int, format encodeFormat) func() {
	tb.Helper()
	records := whaleWorkload.records(tb, cells)
	switch segment {
	case filestreamstats.SegmentHandlerIngest:
		return func() {
			for _, record := range records {
				readHistory(tb, record)
			}
		}
	case filestreamstats.SegmentHandlerEmit:
		histories := make([]*runhistory.RunHistory, 0, len(records))
		for _, record := range records {
			histories = append(histories, readHistory(tb, record))
		}
		return func() {
			for _, history := range histories {
				emitHistory(tb, history, format)
			}
		}
	case filestreamstats.SegmentTxLogMarshal:
		return txLogHop(tb, emittedRecords(tb, records, format), format.json)
	case filestreamstats.SegmentUploadIngest:
		records = emittedRecords(tb, records, format)
		return func() {
			for _, record := range records {
				readHistory(tb, record)
			}
		}
	case filestreamstats.SegmentUploadRender:
		return renderHistoryHop(tb, emittedRecords(tb, records, format), format.typed)
	default:
		return encodeRequestHop(tb, segment, emittedRecords(tb, records, format), format.typed)
	}
}

func renderHistoryHop(tb testing.TB, records []*spb.HistoryRecord, typed bool) func() {
	tb.Helper()
	histories := make([]HistoryUpdate, 0, len(records))
	for _, record := range records {
		histories = append(histories, HistoryUpdate{
			Row: readHistory(tb, record), Cells: len(record.GetItem()),
		})
	}
	ctx := UpdateContext{
		Settings: settings.New(), typedHistory: typed,
		MakeRequest: func(*FileStreamRequest) {},
	}
	return func() {
		for _, update := range histories {
			if err := update.Apply(ctx); err != nil {
				tb.Fatal("could not apply history update")
			}
		}
	}
}

func encodeRequestHop(
	tb testing.TB, segment string, records []*spb.HistoryRecord, typed bool,
) func() {
	tb.Helper()
	switch segment {
	case filestreamstats.SegmentRequestMarshal:
		fs := fileStream{typedHistoryEnabled: typed}
		requests := make([]*FileStreamRequestJSON, 0)
		drainHistory(
			tb,
			records,
			typed,
			defaultMaxRequestSizeBytes,
			func(request *FileStreamRequestJSON) { requests = append(requests, request) },
		)
		return func() {
			for _, request := range requests {
				if _, _, err := fs.marshalRequest(request); err != nil {
					tb.Fatal("could not marshal filestream request")
				}
			}
		}
	case filestreamstats.SegmentRequestCompress:
		fs := fileStream{}
		var bodies [][]byte
		encodeHistory(
			tb,
			records,
			typed,
			defaultMaxRequestSizeBytes,
			func(body []byte) { bodies = append(bodies, body) },
		)
		return func() {
			for _, body := range bodies {
				if _, err := fs.gzipTimed(body); err != nil {
					tb.Fatal("could not compress filestream request")
				}
			}
		}
	}
	tb.Fatalf("no benchmark for segment %s", segment)
	return nil
}

func txLogHop(tb testing.TB, records []*spb.HistoryRecord, includeJSON bool) func() {
	tb.Helper()
	var version uint8
	if !includeJSON {
		version = 1
	}
	path := filepath.Join(tb.TempDir(), "bench.wandb")
	writer, err := transactionlog.OpenWriter(path, version)
	if err != nil {
		tb.Fatal("could not open transaction log")
	}
	tb.Cleanup(func() {
		if err := writer.Close(); err != nil {
			tb.Error("could not close transaction log")
		}
	})
	messages := make([]*spb.Record, 0, len(records))
	for _, record := range records {
		messages = append(messages, &spb.Record{RecordType: &spb.Record_History{History: record}})
	}
	return func() {
		for _, message := range messages {
			if err := writer.Write(message); err != nil {
				tb.Fatal("could not write history record to transaction log")
			}
		}
	}
}
