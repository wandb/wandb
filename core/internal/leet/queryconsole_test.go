package leet_test

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func outputRecord(line string, stderr bool, at time.Time) *spb.Record {
	rec := &spb.OutputRawRecord{OutputType: spb.OutputRawRecord_STDOUT, Line: line}
	if stderr {
		rec.OutputType = spb.OutputRawRecord_STDERR
	}
	if !at.IsZero() {
		rec.Timestamp = timestamppb.New(at)
	}
	return &spb.Record{RecordType: &spb.Record_OutputRaw{OutputRaw: rec}}
}
