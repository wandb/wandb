package stream_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filestreamtest"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/mailbox"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/runfiles"
	"github.com/wandb/wandb/core/internal/runhandle"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/runupserter"
	"github.com/wandb/wandb/core/internal/runupsertertest"
	"github.com/wandb/wandb/core/internal/runworktest"
	wbsettings "github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/stream"
	"github.com/wandb/wandb/core/internal/watchertest"
	"github.com/wandb/wandb/core/pkg/artifacts"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const validLinkArtifactResponse = `{
	"linkArtifact": { "versionIndex": 0 }
}`

type testFixtures struct {
	Sender    *stream.Sender
	RunHandle *runhandle.RunHandle
	Settings  *wbsettings.Settings
	Logger    *observability.CoreLogger
	Logs      *bytes.Buffer
}

func makeSender(t *testing.T, client graphql.Client) testFixtures {
	return makeSenderWithFileStream(t, client, nil)
}

func makeSenderWithFileStream(
	t *testing.T,
	client graphql.Client,
	fileStream filestream.FileStream,
	configure ...func(*stream.SenderFactory),
) testFixtures {
	t.Helper()
	runWork := runworktest.New()
	t.Cleanup(runWork.Abort)
	logger, logs := observabilitytest.NewRecordingTestLogger(t)
	settings := wbsettings.From(&spb.Settings{
		RunId:    &wrapperspb.StringValue{Value: "run1"},
		Console:  &wrapperspb.StringValue{Value: "off"},
		ApiKey:   &wrapperspb.StringValue{Value: "test-api-key"},
		SyncDir:  wrapperspb.String(t.TempDir()),
		XPrimary: wrapperspb.Bool(true),
	})
	baseURL := stream.BaseURLFromSettings(logger, settings)
	credentialProvider := stream.CredentialsFromSettings(logger, settings)
	fileStreamFactory := &filestream.FileStreamFactory{
		FeatureProvider: featurechecker.New(nil, logger),
		Logger:          logger,
		Printer:         observability.NewPrinter(0),
		Settings:        settings,
	}
	fileTransferManager := stream.NewFileTransferManager(
		baseURL,
		filetransfer.NewFileTransferStats(),
		logger,
		settings,
	)
	runHandle := runhandle.New()
	fileWatcher := watchertest.NewFakeWatcher()
	runfilesUploaderFactory := &runfiles.UploaderFactory{
		FileTransfer: fileTransferManager,
		FileWatcher:  fileWatcher,
		GraphQL:      client,
		Logger:       logger,
		Settings:     settings,
		RunHandle:    runHandle,
	}
	if fileStream != nil {
		upserter := runupsertertest.NewTestUpserter(
			t,
			"test-entity",
			"test-project",
			"run1",
			runupserter.RunUpserterParams{Settings: settings},
		)
		finishInit := runHandle.WillInit()
		assert.NoError(t, runHandle.Init(upserter))
		finishInit()
	}

	senderFactory := stream.SenderFactory{
		BaseURL:                 baseURL,
		CredentialProvider:      credentialProvider,
		Logger:                  logger,
		Printer:                 observability.NewPrinter(0),
		Settings:                settings,
		FileStreamFactory:       fileStreamFactory,
		FileTransferManager:     fileTransferManager,
		FileTransferStats:       filetransfer.NewFileTransferStats(),
		FileWatcher:             fileWatcher,
		RunfilesUploaderFactory: runfilesUploaderFactory,
		Mailbox:                 mailbox.New(),
		GraphqlClient:           client,
		Peeker:                  &observability.Peeker{},
		FeatureProvider:         featurechecker.New(nil, logger),
		RunHandle:               runHandle,
	}
	for _, apply := range configure {
		apply(&senderFactory)
	}
	var sender *stream.Sender
	if fileStream != nil {
		sender = senderFactory.NewWithFileStream(runWork, fileStream)
	} else {
		sender = senderFactory.New(runWork)
	}
	return testFixtures{
		Sender:    sender,
		RunHandle: runHandle,
		Settings:  settings,
		Logger:    logger,
		Logs:      logs,
	}
}

type hangingFeaturesClient struct{ canceled chan struct{} }

func (c *hangingFeaturesClient) MakeRequest(
	ctx context.Context,
	_ *graphql.Request,
	_ *graphql.Response,
) error {
	<-ctx.Done()
	close(c.canceled)
	return ctx.Err()
}

type runEventTimer struct {
	delay time.Duration
	fire  chan time.Time
}

func eventTimers(factory *stream.SenderFactory, timers chan<- runEventTimer) {
	factory.After = func(delay time.Duration) <-chan time.Time {
		timer := runEventTimer{delay, make(chan time.Time, 1)}
		timers <- timer
		return timer.fire
	}
}

func nextEventTimer(t *testing.T, timers <-chan runEventTimer) runEventTimer {
	t.Helper()
	select {
	case timer := <-timers:
		return timer
	case <-time.After(time.Second):
		t.Fatal("capability lookup did not schedule a timer")
		return runEventTimer{}
	}
}

func eventIDs(t *testing.T, fileStream *filestreamtest.FakeFileStream) []string {
	t.Helper()
	var ids []string
	for _, update := range fileStream.GetUpdates() {
		event, ok := update.(filestream.RunEventUpdate)
		if !ok {
			continue
		}
		var body struct {
			EventID string `json:"event_id"`
		}
		require.NoError(t, json.Unmarshal([]byte(event), &body))
		ids = append(ids, body.EventID)
	}
	return ids
}

func sendEvent(sender *stream.Sender, id string) {
	sender.SendRecord(
		&spb.Record{RecordType: &spb.Record_Event{Event: &spb.EventRecord{EventId: id}}},
		nil,
	)
}

func finishEventSender(t *testing.T, sender *stream.Sender) {
	t.Helper()
	request, responses := runworktest.SimpleRequest(t, "exit")
	go sender.SendRecord(
		&spb.Record{RecordType: &spb.Record_Exit{Exit: &spb.RunExitRecord{}}},
		request,
	)
	select {
	case <-responses:
	case <-time.After(3 * time.Second):
		t.Fatal("event capability lookup blocked run completion")
	}
}

func TestEventLookupDoesNotBlockHistory(t *testing.T) {
	client := gqlmock.NewMockClient()
	client.StubMatchHang(gqlmock.WithOpName("ServerFeaturesQuery"))
	fileStream := filestreamtest.NewFakeFileStream()
	x := makeSenderWithFileStream(t, client, fileStream,
		func(factory *stream.SenderFactory) {
			factory.FeatureProvider = featurechecker.New(client, factory.Logger)
		})
	require.NoError(t, os.MkdirAll(x.Settings.GetFilesDir(), 0o700))
	done := make(chan struct{})
	go func() {
		sendEvent(x.Sender, "pending")
		x.Sender.SendRecord(
			&spb.Record{RecordType: &spb.Record_History{History: &spb.HistoryRecord{}}},
			nil,
		)
		close(done)
	}()
	select {
	case <-done:
		assert.NotEmpty(t, fileStream.GetUpdates())
		assert.Empty(t, eventIDs(t, fileStream))
	case <-time.After(time.Second):
		t.Error("event capability lookup blocked history")
	}
	finishEventSender(t, x.Sender)
}

func TestSendEventFeature(t *testing.T) {
	for _, tc := range []struct{ enabled, shared bool }{
		{false, false}, {false, true}, {true, false}, {true, true},
	} {
		t.Run(fmt.Sprintf("enabled=%v/shared=%v", tc.enabled, tc.shared), func(t *testing.T) {
			fileStream := filestreamtest.NewFakeFileStream()
			printer := observability.NewPrinter(10)
			x := makeSenderWithFileStream(t, gqlmock.NewMockClient(), fileStream,
				func(factory *stream.SenderFactory) {
					factory.RunHandle = runhandle.New()
					factory.Settings.Proto.XShared = wrapperspb.Bool(tc.shared)
					factory.Printer = printer
					factory.FeatureProvider = featurechecker.NewPreloaded(
						map[spb.ServerFeature]bool{spb.ServerFeature_RUN_EVENTS: tc.enabled},
					)
				})
			sendEvent(x.Sender, "first")
			sendEvent(x.Sender, "second")
			finishEventSender(t, x.Sender)
			if tc.enabled {
				assert.Equal(t, []string{"first", "second"}, eventIDs(t, fileStream))
				assert.Empty(t, printer.Read())
			} else {
				assert.Empty(t, eventIDs(t, fileStream))
				assert.Equal(t, []observability.PrinterMessage{
					{
						Severity: observability.Warning,
						Content:  "this W&B server does not accept run events; run.log_event() events will not be uploaded",
					},
				}, printer.Read())
			}
		})
	}
}

func TestSendEventFeatureLookupRetry(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%v", enabled), func(t *testing.T) {
			client := gqlmock.NewMockClient()
			client.StubMatchWithError(
				gqlmock.WithOpName("ServerFeaturesQuery"),
				fmt.Errorf("temporary failure"),
			)
			client.StubMatchOnce(
				gqlmock.WithOpName("ServerFeaturesQuery"),
				fmt.Sprintf(
					`{"serverInfo":{"features":[{"name":"RUN_EVENTS","isEnabled":%v}]}}`,
					enabled,
				),
			)
			client.StubMatchOnce(
				gqlmock.WithOpName("CreateRunFiles"),
				`{"createRunFiles":{"runID":"run1","uploadHeaders":[],"files":[]}}`,
			)
			timers := make(chan runEventTimer, 10)
			fileStream := filestreamtest.NewFakeFileStream()
			printer := observability.NewPrinter(10)
			x := makeSenderWithFileStream(t, client, fileStream,
				func(factory *stream.SenderFactory) {
					eventTimers(factory, timers)
					factory.Printer = printer
					factory.FeatureProvider = featurechecker.New(client, factory.Logger)
				})
			require.NoError(t, os.MkdirAll(x.Settings.GetFilesDir(), 0o700))
			sendEvent(x.Sender, "first")
			timer := nextEventTimer(t, timers)
			sendEvent(x.Sender, "second")
			assert.Empty(t, fileStream.GetUpdates())
			assert.Len(t, client.AllRequests(), 1)
			timer.fire <- time.Now()
			require.Eventually(t, func() bool {
				x.Sender.SendRecord(
					&spb.Record{RecordType: &spb.Record_History{History: &spb.HistoryRecord{}}},
					nil,
				)
				return len(eventIDs(t, fileStream)) == 2 || len(printer.Read()) == 1
			}, time.Second, time.Millisecond)
			if enabled {
				assert.Equal(t, []string{"first", "second"}, eventIDs(t, fileStream))
			} else {
				assert.Empty(t, eventIDs(t, fileStream))
			}
			assert.Len(t, client.AllRequests(), 2)
			finishEventSender(t, x.Sender)
			assert.Empty(t, printer.Read())
			assert.True(t, client.AllStubsUsed())
		})
	}
}

func TestSendEventFeatureLookupBackoff(t *testing.T) {
	client := gqlmock.NewMockClient()
	for range 7 {
		client.StubMatchWithError(
			gqlmock.WithOpName("ServerFeaturesQuery"),
			fmt.Errorf("server unreachable"),
		)
	}
	timers := make(chan runEventTimer, 10)
	x := makeSenderWithFileStream(t, client, filestreamtest.NewFakeFileStream(),
		func(factory *stream.SenderFactory) {
			eventTimers(factory, timers)
			factory.RunHandle = runhandle.New()
			factory.FeatureProvider = featurechecker.New(client, factory.Logger)
		})
	sendEvent(x.Sender, "pending")
	for i, window := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		timer := nextEventTimer(t, timers)
		assert.Equal(t, window, timer.delay)
		for range 20 {
			sendEvent(x.Sender, "pending")
		}
		assert.Len(t, client.AllRequests(), i+1)
		timer.fire <- time.Now()
	}
	nextEventTimer(t, timers)
}

func TestSendPendingEventsByteCap(t *testing.T) {
	client := gqlmock.NewMockClient()
	client.StubMatchWithError(
		gqlmock.WithOpName("ServerFeaturesQuery"),
		fmt.Errorf("server unreachable"),
	)
	client.StubMatchOnce(
		gqlmock.WithOpName("ServerFeaturesQuery"),
		`{"serverInfo":{"features":[{"name":"RUN_EVENTS","isEnabled":true}]}}`,
	)
	fileStream := filestreamtest.NewFakeFileStream()
	printer := observability.NewPrinter(10)
	timers := make(chan runEventTimer, 10)
	x := makeSenderWithFileStream(t, client, fileStream,
		func(factory *stream.SenderFactory) {
			eventTimers(factory, timers)
			factory.RunHandle = runhandle.New()
			factory.Printer = printer
			factory.FeatureProvider = featurechecker.New(client, factory.Logger)
		})
	message := strings.Repeat("\n", 1<<20)
	for i := range 10 {
		x.Sender.SendRecord(
			&spb.Record{
				RecordType: &spb.Record_Event{
					Event: &spb.EventRecord{EventId: fmt.Sprint(i), Message: &message},
				},
			},
			nil,
		)
	}
	warnings := printer.Read()
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0].Content, "dropped")
	timer := nextEventTimer(t, timers)
	assert.Equal(t, 30*time.Second, timer.delay)
	timer.fire <- time.Now()
	require.Eventually(t, func() bool {
		x.Sender.SendRecord(
			&spb.Record{RecordType: &spb.Record_Footer{Footer: &spb.FooterRecord{}}},
			nil,
		)
		return len(eventIDs(t, fileStream)) > 0
	}, time.Second, time.Millisecond)
	assert.Equal(t, []string{"3", "4", "5", "6", "7", "8", "9"}, eventIDs(t, fileStream))
	finishEventSender(t, x.Sender)
	assert.Contains(t, x.Logs.String(), `"droppedRunEvents":3`)
	assert.Empty(t, printer.Read())
}

func TestSendPendingEventsBelowByteCap(t *testing.T) {
	fileStream := filestreamtest.NewFakeFileStream()
	client := gqlmock.NewMockClient()
	client.StubMatchWithError(
		gqlmock.WithOpName("ServerFeaturesQuery"),
		fmt.Errorf("temporary failure"),
	)
	client.StubMatchOnce(
		gqlmock.WithOpName("ServerFeaturesQuery"),
		`{"serverInfo":{"features":[{"name":"RUN_EVENTS","isEnabled":true}]}}`,
	)
	timers := make(chan runEventTimer, 10)
	x := makeSenderWithFileStream(t, client, fileStream,
		func(factory *stream.SenderFactory) {
			eventTimers(factory, timers)
			factory.RunHandle = runhandle.New()
			factory.FeatureProvider = featurechecker.New(client, factory.Logger)
		})
	for i := range 1100 {
		sendEvent(x.Sender, fmt.Sprint(i))
	}
	timer := nextEventTimer(t, timers)
	timer.fire <- time.Now()
	require.Eventually(t, func() bool {
		x.Sender.SendRecord(
			&spb.Record{RecordType: &spb.Record_Footer{Footer: &spb.FooterRecord{}}},
			nil,
		)
		return len(fileStream.GetUpdates()) == 1100
	}, time.Second, time.Millisecond)
	ids := eventIDs(t, fileStream)
	require.Len(t, ids, 1100)
	assert.Equal(t, "0", ids[0])
	assert.Equal(t, "1099", ids[1099])
	finishEventSender(t, x.Sender)
}

func TestSendPendingEventUnknownOnExit(t *testing.T) {
	client := &hangingFeaturesClient{canceled: make(chan struct{})}
	fileStream := filestreamtest.NewFakeFileStream()
	printer := observability.NewPrinter(10)
	x := makeSenderWithFileStream(t, client, fileStream,
		func(factory *stream.SenderFactory) {
			factory.RunHandle = runhandle.New()
			factory.Printer = printer
			factory.FeatureProvider = featurechecker.New(client, factory.Logger)
		})
	sendEvent(x.Sender, "first")
	sendEvent(x.Sender, "second")
	start := time.Now()
	finishEventSender(t, x.Sender)
	assert.Less(t, time.Since(start), 2500*time.Millisecond)
	assert.Empty(t, fileStream.GetUpdates())
	warnings := printer.Read()
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0].Content, "2 run events")
	select {
	case <-client.canceled:
	case <-time.After(time.Second):
		t.Fatal("capability lookup was not canceled at exit")
	}
}

func TestSendEventAfterExit(t *testing.T) {
	fileStream := filestreamtest.NewFakeFileStream()
	x := makeSenderWithFileStream(t, gqlmock.NewMockClient(), fileStream,
		func(factory *stream.SenderFactory) {
			factory.RunHandle = runhandle.New()
			factory.FeatureProvider = featurechecker.NewPreloaded(
				map[spb.ServerFeature]bool{spb.ServerFeature_RUN_EVENTS: true},
			)
		})
	request, responses := runworktest.SimpleRequest(t, "exit")
	x.Sender.SendRecord(&spb.Record{
		RecordType: &spb.Record_Exit{Exit: &spb.RunExitRecord{}},
	}, request)
	select {
	case <-responses:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish")
	}
	x.Sender.SendRecord(&spb.Record{
		RecordType: &spb.Record_Event{Event: &spb.EventRecord{EventId: "late"}},
	}, nil)

	assert.Empty(t, fileStream.GetUpdates())
}

func TestSendExitBeforeRunInitialization(t *testing.T) {
	client := gqlmock.NewMockClient()
	x := makeSender(t, client)
	require.NoError(t, os.MkdirAll(x.Settings.GetFilesDir(), 0o700))
	request, responses := runworktest.SimpleRequest(t, "exit")
	x.Sender.SendRecord(&spb.Record{
		RecordType: &spb.Record_Exit{Exit: &spb.RunExitRecord{}},
	}, request)

	select {
	case response := <-responses:
		require.NotNil(t, response.GetResultCommunicate().GetExitResult())
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish")
	}

	assert.Empty(t, client.AllRequests())
	files, err := os.ReadDir(x.Settings.GetFilesDir())
	require.NoError(t, err)
	assert.Empty(t, files)
	for _, entry := range observabilitytest.ExtractLogs(t, x.Logs) {
		assert.NotEqual(t, "ERROR", entry["level"], entry["msg"])
	}
}

func TestSendSummaryIgnoresInboundStep(t *testing.T) {
	fileStream := filestreamtest.NewFakeFileStream()
	x := makeSenderWithFileStream(t, gqlmock.NewMockClient(), fileStream)

	x.Sender.SendRecord(&spb.Record{
		RecordType: &spb.Record_History{
			History: &spb.HistoryRecord{
				Item: []*spb.HistoryItem{
					{NestedKey: []string{"loss"}, ValueJson: "1.23"},
				},
			},
		},
	}, nil)
	x.Sender.SendRecord(&spb.Record{
		RecordType: &spb.Record_Summary{
			Summary: &spb.SummaryRecord{
				Update: []*spb.SummaryItem{
					{Key: "loss", ValueJson: "1.23"},
					{Key: "_step", ValueJson: "999"},
				},
			},
		},
	}, nil)

	request := fileStream.GetRequest(x.Settings)

	summary := runsummary.New()
	request.SummaryUpdates.Apply(summary)
	summaryMap := summary.ToNestedMaps()
	assert.Equal(t, map[string]any{"loss": 1.23, "_step": int64(0)}, summaryMap)
}

func TestSendHistoryAppliesSteps(t *testing.T) {
	fileStream := filestreamtest.NewFakeFileStream()
	x := makeSenderWithFileStream(t, gqlmock.NewMockClient(), fileStream)

	x.Sender.SendRecord(&spb.Record{
		RecordType: &spb.Record_History{History: &spb.HistoryRecord{
			Item: []*spb.HistoryItem{
				{NestedKey: []string{"loss"}, ValueJson: "1.23"},
			},
		}},
	}, nil)

	request := fileStream.GetRequest(x.Settings)
	require.Len(t, request.HistoryLines, 1)
	assert.JSONEq(t, `{"loss": 1.23, "_step": 0}`, request.HistoryLines[0])

	// _step is in the history row, so an incremental summary leaves it out.
	withoutHistory := runsummary.New()
	request.SummaryUpdates.ApplyWithoutHistory(withoutHistory)
	assert.True(t, withoutHistory.IsEmpty())
}

func sendHistoryItems(x testFixtures, items ...*spb.HistoryItem) {
	x.Sender.SendRecord(&spb.Record{
		RecordType: &spb.Record_History{History: &spb.HistoryRecord{Item: items}},
	}, nil)
}

func TestSendHistoryUploadsTypedValuesAndPaths(t *testing.T) {
	fileStream := filestreamtest.NewFakeFileStream()
	x := makeSenderWithFileStream(t, gqlmock.NewMockClient(), fileStream)

	sendHistoryItems(x,
		&spb.HistoryItem{Key: "null", Value: &spb.HistoryItem_None{}},
		&spb.HistoryItem{
			Key:   "false",
			Value: &spb.HistoryItem_Boolean{Boolean: false},
		},
		&spb.HistoryItem{
			Key:   "zero",
			Value: &spb.HistoryItem_Integer{Integer: 0},
		},
		&spb.HistoryItem{
			Key:   "float",
			Value: &spb.HistoryItem_Number{Number: 1.0},
		},
		&spb.HistoryItem{
			Key:   "empty",
			Value: &spb.HistoryItem_Text{Text: ""},
		},
		&spb.HistoryItem{
			NestedKey: []string{"nested", "object"},
			Value:     &spb.HistoryItem_Json{Json: `{"a": 1, "b": {"c": true}}`},
		},
		&spb.HistoryItem{
			NestedKey: []string{"nested", "array"},
			Value:     &spb.HistoryItem_Json{Json: `[1, {"x": null}]`},
		},
	)

	rows := fileStream.GetRequest(x.Settings).HistoryLines
	require.Len(t, rows, 1)
	assert.JSONEq(t, `{
		"_step": 0,
		"null":  null,
		"false": false,
		"zero":  0,
		"float": 1,
		"empty": "",
		"nested": {
			"object": {	"a": 1, "b": {"c": true}},
			"array": [1, {"x": null}]
		}
	}`, rows[0])
}

func TestSendHistoryPrefersTypedValues(t *testing.T) {
	fileStream := filestreamtest.NewFakeFileStream()
	x := makeSenderWithFileStream(t, gqlmock.NewMockClient(), fileStream)

	sendHistoryItems(x,
		&spb.HistoryItem{
			Key:       "typed",
			Value:     &spb.HistoryItem_Integer{Integer: 7},
			ValueJson: "99",
		},
		&spb.HistoryItem{Key: "legacy", ValueJson: `{"a": [false, 2]}`},
	)

	rows := fileStream.GetRequest(x.Settings).HistoryLines
	require.Len(t, rows, 1)
	assert.JSONEq(t, `{
		"typed":  7,
		"legacy": {"a": [false, 2]},
		"_step":  0
	}`, rows[0])
}

func TestSendHistoryPreservesTypedStep(t *testing.T) {
	fileStream := filestreamtest.NewFakeFileStream()
	x := makeSenderWithFileStream(t, gqlmock.NewMockClient(), fileStream)

	sendHistoryItems(x,
		&spb.HistoryItem{Key: "_step", Value: &spb.HistoryItem_Integer{Integer: 5}},
		&spb.HistoryItem{Key: "first", Value: &spb.HistoryItem_Boolean{Boolean: true}},
	)
	sendHistoryItems(x,
		&spb.HistoryItem{Key: "second", Value: &spb.HistoryItem_Integer{Integer: 2}},
	)

	rows := fileStream.GetRequest(x.Settings).HistoryLines
	require.Len(t, rows, 2)
	assert.JSONEq(t, `{	"_step": 5, "first": true}`, rows[0])
	assert.JSONEq(t, `{	"_step": 6, "second": 2}`, rows[1])
}

// Verify that arguments are properly passed through to graphql
func TestSendLinkArtifact(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	x := makeSender(t, mockGQL)

	// 1. When both clientId and serverId are sent, serverId is used
	linkArtifact := &spb.Record{
		RecordType: &spb.Record_Request{
			Request: &spb.Request{
				RequestType: &spb.Request_LinkArtifact{
					LinkArtifact: &spb.LinkArtifactRequest{
						ClientId:         "clientId",
						ServerId:         "serverId",
						PortfolioName:    "portfolioName",
						PortfolioEntity:  "portfolioEntity",
						PortfolioProject: "portfolioProject",
					},
				},
			},
		},
		Control: &spb.Control{
			MailboxSlot: "junk",
		},
	}

	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("LinkArtifact"),
		validLinkArtifactResponse,
	)
	request, outputs := runworktest.SimpleRequest(t, "test-id")
	x.Sender.SendRecord(linkArtifact, request)
	<-outputs

	requests := mockGQL.AllRequests()
	assert.Len(t, requests, 1)
	gqlmock.AssertVariables(t,
		requests[0],
		gqlmock.GQLVar("projectName", gomock.Eq("portfolioProject")),
		gqlmock.GQLVar("entityName", gomock.Eq("portfolioEntity")),
		gqlmock.GQLVar("artifactPortfolioName", gomock.Eq("portfolioName")),
		gqlmock.GQLVar("clientId", gomock.Eq(nil)),
		gqlmock.GQLVar("artifactId", gomock.Eq("serverId")))

	// 2. When only clientId is sent, clientId is used
	linkArtifact = &spb.Record{
		RecordType: &spb.Record_Request{
			Request: &spb.Request{
				RequestType: &spb.Request_LinkArtifact{
					LinkArtifact: &spb.LinkArtifactRequest{
						ClientId:         "clientId",
						ServerId:         "",
						PortfolioName:    "portfolioName",
						PortfolioEntity:  "portfolioEntity",
						PortfolioProject: "portfolioProject",
					},
				},
			},
		},
	}

	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("LinkArtifact"),
		validLinkArtifactResponse,
	)
	request, outputs = runworktest.SimpleRequest(t, "test-id")
	x.Sender.SendRecord(linkArtifact, request)
	<-outputs

	requests = mockGQL.AllRequests()
	assert.Len(t, requests, 2)
	gqlmock.AssertVariables(t,
		requests[1],
		gqlmock.GQLVar("projectName", gomock.Eq("portfolioProject")),
		gqlmock.GQLVar("entityName", gomock.Eq("portfolioEntity")),
		gqlmock.GQLVar("artifactPortfolioName", gomock.Eq("portfolioName")),
		gqlmock.GQLVar("clientId", gomock.Eq("clientId")),
		gqlmock.GQLVar("artifactId", gomock.Eq(nil)))

	// 3. When only serverId is sent, serverId is used
	linkArtifact = &spb.Record{
		RecordType: &spb.Record_Request{
			Request: &spb.Request{
				RequestType: &spb.Request_LinkArtifact{
					LinkArtifact: &spb.LinkArtifactRequest{
						ClientId:         "",
						ServerId:         "serverId",
						PortfolioName:    "portfolioName",
						PortfolioEntity:  "portfolioEntity",
						PortfolioProject: "portfolioProject",
					},
				},
			},
		},
	}

	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("LinkArtifact"),
		validLinkArtifactResponse,
	)
	request, outputs = runworktest.SimpleRequest(t, "test-id")
	x.Sender.SendRecord(linkArtifact, request)
	<-outputs

	requests = mockGQL.AllRequests()
	assert.Len(t, requests, 3)
	gqlmock.AssertVariables(t,
		requests[2],
		gqlmock.GQLVar("projectName", gomock.Eq("portfolioProject")),
		gqlmock.GQLVar("entityName", gomock.Eq("portfolioEntity")),
		gqlmock.GQLVar("artifactPortfolioName", gomock.Eq("portfolioName")),
		gqlmock.GQLVar("clientId", gomock.Eq(nil)),
		gqlmock.GQLVar("artifactId", gomock.Eq("serverId")))
}

func TestSendUseArtifact(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	x := makeSender(t, mockGQL)

	useArtifact := &spb.Record{
		RecordType: &spb.Record_UseArtifact{
			UseArtifact: &spb.UseArtifactRecord{
				Id:      "artifactId",
				Type:    "job",
				Name:    "artifactName",
				Partial: nil,
			},
		},
	}
	// verify doesn't panic if used job artifact
	x.Sender.SendRecord(useArtifact, nil)

	// verify doesn't panic if partial job is broken
	useArtifact = &spb.Record{
		RecordType: &spb.Record_UseArtifact{
			UseArtifact: &spb.UseArtifactRecord{
				Id:   "artifactId",
				Type: "job",
				Name: "artifactName",
				Partial: &spb.PartialJobArtifact{
					JobName: "jobName",
					SourceInfo: &spb.JobSource{
						SourceType: "repo",
						Source: &spb.Source{
							Git: &spb.GitSource{
								GitInfo: &spb.GitInfo{
									Commit: "commit",
									Remote: "remote",
								},
							},
						},
					},
				},
			},
		},
	}
	x.Sender.SendRecord(useArtifact, nil)
}

var validFetchOrgEntityFromEntityResponse = `{
	"entity": {
		"organization": {
			"name": "orgName",
			"orgEntity": {
				"name": "orgEntityName_123"
			}
		}
	}
}`

func TestLinkRegistryArtifact(t *testing.T) {
	registryProject := artifacts.RegistryProjectPrefix + "projectName"
	expectLinkArtifactFailure := "expect link artifact to fail, wrong org entity"

	testCases := []struct {
		name              string
		inputOrganization string
		errorMessage      string
	}{
		{"Link registry artifact with orgName", "orgName", ""},
		{
			"Link registry artifact with orgEntity name",
			"orgEntityName_123",
			"",
		},
		{"Link registry artifact with short hand path", "", ""},
		{
			"Link with wrong org/orgEntity name",
			"potato",
			"update the target path",
		},
	}
	for _, tc := range testCases {
		mockGQL := gqlmock.NewMockClient()

		newLinker := func(req *spb.LinkArtifactRequest) *artifacts.ArtifactLinker {
			return &artifacts.ArtifactLinker{
				Ctx:           context.Background(),
				LinkArtifact:  req,
				GraphqlClient: mockGQL,
			}
		}

		t.Run("Link registry artifact with orgName", func(t *testing.T) {
			req := &spb.LinkArtifactRequest{
				ClientId:              "clientId123",
				PortfolioName:         "portfolioName",
				PortfolioEntity:       "entityName",
				PortfolioProject:      registryProject,
				PortfolioAliases:      nil,
				PortfolioOrganization: tc.inputOrganization,
			}

			mockGQL.StubMatchOnce(
				gqlmock.WithOpName("LinkArtifact"),
				validLinkArtifactResponse,
			)

			mockGQL.StubMatchOnce(
				gqlmock.WithOpName("FetchOrgEntityFromEntity"),
				validFetchOrgEntityFromEntityResponse,
			)

			linker := newLinker(req)
			_, err := linker.Link()
			if err != nil {
				assert.NotEmpty(t, tc.errorMessage)
				assert.ErrorContainsf(t, err, tc.errorMessage,
					"Expected error containing: %s", tc.errorMessage)
				return
			}

			// This error is not triggered by Link() because its linkArtifact that fails
			// and we aren't actually calling it.
			// Here we are checking that the org entity being passed into linkArtifact
			// is wrong so we know the query will fail.
			if tc.errorMessage == expectLinkArtifactFailure {
				requests := mockGQL.AllRequests()
				assert.Len(t, requests, 2)

				// Confirms that the request is incorrectly put into link artifact graphql request
				gqlmock.AssertVariables(t,
					requests[1],
					gqlmock.GQLVar("projectName", gomock.Eq(registryProject)),
					// Here the entity name is not orgEntityName_123 and this will fail if actually called
					gqlmock.GQLVar("entityName", gomock.Not(gomock.Eq("orgEntityName_123"))),
					gqlmock.GQLVar("artifactPortfolioName", gomock.Eq("portfolioName")),
					gqlmock.GQLVar("clientId", gomock.Eq("clientId123")),
					gqlmock.GQLVar("artifactId", gomock.Nil()))
			} else {
				// If no error, check that we are passing in the correct org entity name into linkArtifact
				assert.Empty(t, tc.errorMessage)
				assert.NoError(t, err)
				requests := mockGQL.AllRequests()
				assert.Len(t, requests, 2)

				gqlmock.AssertVariables(t,
					requests[1],
					gqlmock.GQLVar("projectName", gomock.Eq(registryProject)),
					gqlmock.GQLVar("entityName", gomock.Eq("orgEntityName_123")),
					gqlmock.GQLVar("artifactPortfolioName", gomock.Eq("portfolioName")),
					gqlmock.GQLVar("clientId", gomock.Eq("clientId123")),
					gqlmock.GQLVar("artifactId", gomock.Nil()))
			}
		})
	}
}
