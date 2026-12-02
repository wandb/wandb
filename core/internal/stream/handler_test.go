package stream_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wandb/wandb/core/internal/runupserter"
	"github.com/wandb/wandb/core/internal/runupsertertest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/runhandle"
	"github.com/wandb/wandb/core/internal/runwork"
	"github.com/wandb/wandb/core/internal/runworktest"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/stream"
	"github.com/wandb/wandb/core/internal/version"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func makeHandler(
	t *testing.T,
	inChan chan runwork.Work,
	commit string,
	skipDerivedSummary bool,
) *stream.Handler {
	t.Helper()

	return makeHandlerWithSettings(t, inChan, commit, &spb.Settings{
		XServerSideDerivedSummary: wrapperspb.Bool(skipDerivedSummary),
	})
}

func makeHandlerWithSettings(
	t *testing.T,
	inChan chan runwork.Work,
	commit string,
	settingsProto *spb.Settings,
	stats ...*filestreamstats.Stats,
) *stream.Handler {
	t.Helper()

	s := settings.From(settingsProto)

	handlerFactory := stream.HandlerFactory{
		Logger:          observabilitytest.NewTestLogger(t),
		Settings:        s,
		TerminalPrinter: observability.NewPrinter(0),
		Commit:          stream.GitCommitHash(commit),
		RunHandle:       runhandle.New(),
	}
	if len(stats) > 0 {
		handlerFactory.Stats = stats[0]
	}
	h := handlerFactory.New(runworktest.New())

	go h.Do(inChan)

	// Wait for the Handler goroutine to finish at the end of each test.
	t.Cleanup(func() {
		close(inChan)
		for range h.OutChan() {
		}
	})

	return h
}

type data struct {
	items    map[string]string
	step     int64
	flush    bool
	stepNil  bool
	flushNil bool
}

func makeFlushRecord() *spb.Record {
	record := &spb.Record{
		RecordType: &spb.Record_Request{
			Request: &spb.Request{
				RequestType: &spb.Request_PartialHistory{
					PartialHistory: &spb.PartialHistoryRequest{
						Action: &spb.HistoryAction{Flush: true},
					},
				},
			},
		},
	}
	return record
}

func makePartialHistoryRecord(d data) *spb.Record {
	items := []*spb.HistoryItem{}
	for k, v := range d.items {
		items = append(items, &spb.HistoryItem{
			NestedKey: strings.Split(k, "."),
			ValueJson: v,
		})
	}
	partialHistoryRequest := &spb.PartialHistoryRequest{
		Item: items,
	}
	if !d.stepNil {
		partialHistoryRequest.Step = &spb.HistoryStep{Num: d.step}
	}
	if !d.flushNil {
		partialHistoryRequest.Action = &spb.HistoryAction{Flush: d.flush}
	}
	record := &spb.Record{
		RecordType: &spb.Record_Request{
			Request: &spb.Request{
				RequestType: &spb.Request_PartialHistory{
					PartialHistory: partialHistoryRequest,
				},
			},
		},
		Control: &spb.Control{
			MailboxSlot: "junk",
		},
	}
	return record
}

func makeHistoryRecord(d data) *spb.Record {
	items := []*spb.HistoryItem{}
	for k, v := range d.items {
		items = append(items, &spb.HistoryItem{
			NestedKey: strings.Split(k, "."),
			ValueJson: v,
		})
	}
	history := &spb.HistoryRecord{
		Item: items,
		Step: &spb.HistoryStep{Num: d.step},
	}
	record := &spb.Record{
		RecordType: &spb.Record_History{
			History: history,
		},
		Control: &spb.Control{
			MailboxSlot: "junk",
		},
	}
	return record
}

func makeOutput(record *spb.Record) data {
	switch x := record.GetRecordType().(type) {
	case *spb.Record_History:
		history := x.History
		if history == nil {
			return data{}
		}
		items := map[string]string{}
		for _, item := range history.Item {
			items[strings.Join(item.NestedKey, ".")] = item.ValueJson
		}
		return data{
			items: items,
			step:  history.Step.Num,
		}
	default:
		return data{}
	}
}

func makeSummaryRecord(d data) *spb.Record {
	items := []*spb.SummaryItem{}
	for k, v := range d.items {
		items = append(items, &spb.SummaryItem{
			NestedKey: strings.Split(k, "."),
			ValueJson: v,
		})
	}
	summary := &spb.SummaryRecord{
		Update: items,
	}
	record := &spb.Record{
		RecordType: &spb.Record_Summary{
			Summary: summary,
		},
		Control: &spb.Control{
			MailboxSlot: "junk",
		},
	}
	return record
}

func makeExitRecord() *spb.Record {
	record := &spb.Record{
		RecordType: &spb.Record_Exit{
			Exit: &spb.RunExitRecord{
				ExitCode: 0,
				Runtime:  1,
			},
		},
	}
	return record
}

type testCase struct {
	name     string
	input    []data
	expected []data
}

func TestHandlePartialHistory(t *testing.T) {
	testCases := []testCase{
		{
			name: "NoFlushIncreaseStepFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step:  0,
					flush: false,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step:  1,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step: 1,
				},
			},
		},
		{
			name: "NoFlushNoIncreaseStepFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step:  0,
					flush: false,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step:  0,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "3",
					},
					step: 0,
				},
			},
		},
		{
			name: "FlushIncreaseStepFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step:  0,
					flush: true,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step:  1,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step: 1,
				},
			},
		},
		{
			name: "FlushNoIncreaseStepFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step:  0,
					flush: true,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step:  0,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
			},
		},
		{
			name: "FlushIncreaseStepNoFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step:  0,
					flush: true,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step:  1,
					flush: false,
				},
				{
					step:  1,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step: 1,
				},
			},
		},
		{
			name: "FlushNoIncreaseStepNoFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step:  0,
					flush: true,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step:  0,
					flush: false,
				},
				{
					step:  0,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
			},
		},
		{
			name: "NoFlushIncreaseStepNoFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step:  0,
					flush: false,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step:  1,
					flush: false,
				},
				{
					step:  1,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step: 1,
				},
			},
		},
		{
			name: "NoFlushNoIncreaseStepNoFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step:  0,
					flush: false,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step:  0,
					flush: false,
				},
				{
					step:  0,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "3",
					},
					step: 0,
				},
			},
		},
		{
			name: "NilStepNilFlushNilStepNilFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					stepNil:  true,
					flushNil: true,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					stepNil:  true,
					flushNil: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step: 1,
				},
			},
		},
		{
			name: "NilStepNilFlushNilStepNoFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					stepNil:  true,
					flushNil: true,
				},
				{
					items: map[string]string{
						"key1": "2",
						"key2": "3",
					},
					stepNil: true,
					flush:   false,
				},
				{
					stepNil: true,
					flush:   true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key1": "2",
						"key2": "3",
					},
					step: 1,
				},
			},
		},
		{
			name: "NilStepNilFlushNilStepFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					stepNil:  true,
					flushNil: true,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					stepNil: true,
					flush:   true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					step: 1,
				},
			},
		},
		{
			name: "StepNoFlushNilStepNilFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					step:  1,
					flush: false,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					stepNil:  true,
					flushNil: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "2",
					},
					step: 1,
				},
			},
		},
		{
			name: "StepFlushNilStepNilFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					step:  1,
					flush: true,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					stepNil:  true,
					flushNil: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					step: 1,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					step: 2,
				},
			},
		},
		{
			name: "StepNilFlushNilStepNilFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					step:     1,
					flushNil: true,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					stepNil:  true,
					flushNil: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "2",
					},
					step: 1,
				},
			},
		},
		{
			name: "NilStepFlushNilStepNilFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					stepNil: true,
					flush:   true,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					stepNil:  true,
					flushNil: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					step: 1,
				},
			},
		},
		{
			name: "NilStepNoFlushNilStepNilFlush",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
					},
					stepNil: true,
					flush:   false,
				},
				{
					items: map[string]string{
						"key1": "2",
					},
					stepNil:  true,
					flushNil: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1": "2",
					},
					step: 0,
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			inChan := make(chan runwork.Work, stream.BufferSize)

			handler := makeHandler(t, inChan, "" /*commit*/, true /*skipDerivedSummary*/)

			for _, d := range tc.input {
				record := makePartialHistoryRecord(d)
				inChan <- runwork.NoRequest(
					runwork.WorkRecord{Record: record},
				)
			}

			inChan <- runwork.NoRequest(
				runwork.WorkRecord{Record: makeFlushRecord()},
			)

			for i, d := range tc.expected {
				record := (<-handler.OutChan()).WorkImpl.(runwork.WorkRecord).Record
				actual := makeOutput(record)
				assert.Equal(t, d.step, actual.step, "wrong step in record %d", i)
				for k, v := range d.items {
					assert.Equal(t, v, actual.items[k], "key=%s", k)
				}
				assert.Equal(t, d.flush, actual.flush, "wrong value of flush in record %d", i)
			}
		},
		)
	}
}

func TestHandleEventAnchor(t *testing.T) {
	for _, tc := range []struct {
		name         string
		shared       bool
		startingStep int64
		commit       bool
		anchor       *spb.EventRecord
		want         *spb.EventRecord
	}{
		{name: "before first commit", anchor: &spb.EventRecord{}, want: &spb.EventRecord{}},
		{name: "last committed step", commit: true, anchor: &spb.EventRecord{}, want: &spb.EventRecord{Anchor: &spb.EventRecord_Step{Step: 7}}},
		{name: "shared", shared: true, commit: true, anchor: &spb.EventRecord{}, want: &spb.EventRecord{}},
		{name: "resumed", startingStep: 20, anchor: &spb.EventRecord{}, want: &spb.EventRecord{Anchor: &spb.EventRecord_Step{Step: 19}}},
		{name: "explicit zero", commit: true, anchor: &spb.EventRecord{Anchor: &spb.EventRecord_Step{Step: 0}}, want: &spb.EventRecord{Anchor: &spb.EventRecord_Step{Step: 0}}},
		{name: "explicit step", anchor: &spb.EventRecord{Anchor: &spb.EventRecord_Step{Step: 12000}}, want: &spb.EventRecord{Anchor: &spb.EventRecord_Step{Step: 12000}}},
		{name: "metric", commit: true, anchor: &spb.EventRecord{Anchor: &spb.EventRecord_Metric{Metric: &spb.EventMetricAnchor{Name: "tokens", Value: 42}}}, want: &spb.EventRecord{Anchor: &spb.EventRecord_Metric{Metric: &spb.EventMetricAnchor{Name: "tokens", Value: 42}}}},
		{name: "time", commit: true, anchor: &spb.EventRecord{Anchor: &spb.EventRecord_Time{Time: timestamppb.New(time.UnixMilli(1234))}}, want: &spb.EventRecord{Anchor: &spb.EventRecord_Time{Time: timestamppb.New(time.UnixMilli(1234))}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := make(chan runwork.Work, stream.BufferSize)
			testSettings := settings.From(
				&spb.Settings{
					XShared:                   wrapperspb.Bool(tc.shared),
					XServerSideDerivedSummary: wrapperspb.Bool(true),
				},
			)
			handle := runhandle.New()
			require.NoError(
				t,
				handle.Init(
					runupsertertest.NewTestUpserterFromRun(
						t,
						&spb.RunRecord{
							Entity:       "entity",
							Project:      "project",
							RunId:        "run",
							StartingStep: tc.startingStep,
						},
						runupserter.RunUpserterParams{Settings: testSettings},
					),
				),
			)
			printer := observability.NewPrinter(0)
			defer printer.Close()
			handler := (&stream.HandlerFactory{Logger: observabilitytest.NewTestLogger(t), Settings: testSettings, TerminalPrinter: printer, RunHandle: handle}).New(
				runworktest.New(),
			)
			go handler.Do(in)
			defer func() {
				close(in)
				for range handler.OutChan() {
				}
			}()
			if tc.commit {
				in <- runwork.NoRequest(runwork.WorkRecord{Record: makePartialHistoryRecord(data{items: map[string]string{"metric": "1.0"}, step: 7, flush: true})})
				history := (<-handler.OutChan()).WorkImpl.(runwork.WorkRecord).Record.GetHistory()
				require.NotNil(t, history)
			}
			in <- runwork.NoRequest(runwork.WorkRecord{Record: &spb.Record{RecordType: &spb.Record_Event{Event: tc.anchor}}})
			record := (<-handler.OutChan()).WorkImpl.(runwork.WorkRecord).Record
			require.NotNil(t, record.GetEvent())
			assert.True(
				t,
				proto.Equal(tc.want, record.GetEvent()),
				"want %v, got %v",
				tc.want,
				record.GetEvent(),
			)
			assert.False(t, record.GetControl().GetLocal())
		})
	}
}

func TestHandlePartialHistory_HistoryValueEncoding(t *testing.T) {
	tests := []struct {
		name      string
		encoding  string
		wantJSON  bool
		wantTyped bool
	}{
		{"default", "", true, false},
		{"json", "json", true, false},
		{"typed", "typed", false, true},
		{"dual write", "json,typed", true, true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inChan := make(chan runwork.Work, stream.BufferSize)
			handler := makeHandlerWithSettings(t, inChan, "", &spb.Settings{
				XHistoryValueEncoding: wrapperspb.String(test.encoding),
				// skip summary records so we only get a history record
				XServerSideDerivedSummary: wrapperspb.Bool(true),
			})

			inChan <- runwork.NoRequest(runwork.WorkRecord{Record: makePartialHistoryRecord(data{
				items: map[string]string{"metric": "1.0"},
				step:  7,
				flush: true,
			})})

			record := (<-handler.OutChan()).WorkImpl.(runwork.WorkRecord).Record
			history := record.GetHistory()
			require.NotNil(t, history)

			byKey := make(map[string]*spb.HistoryItem)
			for _, item := range history.Item {
				byKey[item.GetNestedKey()[0]] = item
				if !test.wantJSON {
					assert.Empty(t, item.ValueJson)
				}
				if !test.wantTyped {
					assert.Nil(t, item.Value)
				}
			}
			if test.wantJSON {
				assert.NotEmpty(t, byKey["metric"].ValueJson)
				assert.NotEmpty(t, byKey["_step"].ValueJson)
				assert.NotEmpty(t, byKey["_runtime"].ValueJson)
			}
			if test.wantTyped {
				assert.IsType(t, &spb.HistoryItem_Number{}, byKey["metric"].Value)
				assert.IsType(t, &spb.HistoryItem_Integer{}, byKey["_step"].Value)
				assert.IsType(t, &spb.HistoryItem_Number{}, byKey["_runtime"].Value)
			}
		})
	}
}

func TestHandleHistory(t *testing.T) {
	testCases := []testCase{
		{
			name: "IncreaseStep",
			input: []data{
				{
					items: map[string]string{
						"key1": "1",
						"key2": "2",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key2": "3",
					},
					step: 1,
				},
				{
					step:  1,
					flush: true,
				},
			},
			expected: []data{
				{
					items: map[string]string{
						"key1":     "1",
						"key2":     "2",
						"_step":    "0",
						"_runtime": "0.000000",
					},
					step: 0,
				},
				{
					items: map[string]string{
						"key2":     "3",
						"_step":    "1",
						"_runtime": "0.000000",
					},
					step: 1,
				},
			},
		},
		// { // TODO: mock out time
		// 	name: "Timestamp",
		// 	input: []data{
		// 		{
		// 			items: map[string]string{
		// 				"key1":       "1",
		// 				"key2":       "2",
		// 				"_timestamp": "1.257894e+09",
		// 			},
		// 			step: 0,
		// 		},
		// 	},
		// 	expected: []data{
		// 		{
		// 			items: map[string]string{
		// 				"key1":     "1",
		// 				"key2":     "2",
		// 				"_runtime": "63393490800.000000",
		// 				"_step":    "0",
		// 			},
		// 			step: 0,
		// 		},
		// 		{
		// 			flush: true,
		// 		},
		// 	},
		// },
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			inChan := make(chan runwork.Work, stream.BufferSize)

			handler := makeHandler(t, inChan, "" /*commit*/, true /*skipDerivedSummary*/)

			for _, d := range tc.input {
				record := makeHistoryRecord(d)
				inChan <- runwork.NoRequest(
					runwork.WorkRecord{Record: record},
				)
			}

			inChan <- runwork.NoRequest(
				runwork.WorkRecord{Record: makeFlushRecord()},
			)

			for _, d := range tc.expected {
				record := (<-handler.OutChan()).WorkImpl.(runwork.WorkRecord).Record
				actual := makeOutput(record)
				if actual.step != d.step {
					t.Errorf("expected step %v, got %v", d.step, actual.step)
				}
				for k, v := range actual.items {
					if d.items[k] != v {
						t.Errorf("expected %v, got %v", v, actual.items[k])
					}
				}
				if d.flush != actual.flush {
					t.Errorf("expected %v, got %v", d.flush, d.flush)
				}
			}
		})
	}

}

func TestHandleHeader(t *testing.T) {
	inChan := make(chan runwork.Work, 1)

	sha := "2a7314df06ab73a741dcb7bc5ecb50cda150b077"

	handler := makeHandler(t, inChan, sha, true /*skipDerivedSummary*/)

	record := &spb.Record{
		RecordType: &spb.Record_Header{
			Header: &spb.HeaderRecord{},
		},
	}
	inChan <- runwork.NoRequest(runwork.WorkRecord{Record: record})

	record = (<-handler.OutChan()).WorkImpl.(runwork.WorkRecord).Record

	versionInfo := fmt.Sprintf("%s+%s", version.Version, sha)
	assert.Equal(
		t,
		versionInfo,
		record.GetHeader().GetVersionInfo().GetProducer(),
		"wrong version info",
	)
}

func TestHandleDerivedSummary(t *testing.T) {
	testCases := []struct {
		name                   string
		skipDerivedSummary     bool
		records                []*spb.Record
		expectedHistoryRecords int
		expectedSummaryRecords int
		expectedExitRecords    int
	}{
		{
			name:               "SkipDerivedSummaryForHistory",
			skipDerivedSummary: true,
			records: []*spb.Record{
				makePartialHistoryRecord(data{
					items: map[string]string{
						"metric1": "42.0",
					},
					step:  1,
					flush: true,
				}),
				makeExitRecord(),
			},
			expectedHistoryRecords: 1,
			expectedSummaryRecords: 0,
			expectedExitRecords:    1,
		},
		{
			name:               "ComputeDerivedSummaryForHistory",
			skipDerivedSummary: false,
			records: []*spb.Record{
				makePartialHistoryRecord(data{
					items: map[string]string{
						"metric1": "42.0",
					},
					step:  1,
					flush: true,
				}),
				makeExitRecord(),
			},
			expectedHistoryRecords: 1,
			// We expect 2 summary records from the partial history record
			// (run timing information + derived summary) and another summary
			// record from the exit record.
			expectedSummaryRecords: 3,
			expectedExitRecords:    1,
		},
		{
			name:               "SkipDerivedSummaryForSummary",
			skipDerivedSummary: true,
			records: []*spb.Record{
				makeSummaryRecord(data{
					items: map[string]string{
						"metric1": "42.0",
					},
				}),
				makeExitRecord(),
			},
			expectedHistoryRecords: 0,
			// We expect a summary record with the run timing information
			// from the exit record and the summary record from the input.
			expectedSummaryRecords: 1,
			expectedExitRecords:    1,
		},
		{
			name:               "ComputeDerivedSummaryForSummary",
			skipDerivedSummary: false,
			records: []*spb.Record{
				makeSummaryRecord(data{
					items: map[string]string{
						"metric1": "42.0",
					},
				}),
				makeExitRecord(),
			},
			expectedHistoryRecords: 0,
			// We expect one summary record from the input (run timing information)
			// and another summary record from the exit record.
			expectedSummaryRecords: 2,
			expectedExitRecords:    1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			inChan := make(chan runwork.Work, 1)

			handler := makeHandler(t, inChan, "" /*commit*/, tc.skipDerivedSummary)

			for _, record := range tc.records {
				inChan <- runwork.NoRequest(runwork.WorkRecord{Record: record})
			}

			seenSummaryRecords := 0
			for range tc.expectedSummaryRecords + tc.expectedHistoryRecords + tc.expectedExitRecords {
				work := <-handler.OutChan()
				record := work.WorkImpl.(runwork.WorkRecord).Record
				if _, ok := record.GetRecordType().(*spb.Record_Summary); ok {
					seenSummaryRecords++
				}
			}

			assert.Equal(
				t,
				tc.expectedSummaryRecords,
				seenSummaryRecords,
				"wrong number of summary records",
			)
		})
	}
}
