package filestream

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// RunEventUpdate contains a structured run event.
type RunEventUpdate string

type eventAttribute struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// NewRunEventUpdate encodes an event for the filestream.
func NewRunEventUpdate(event *spb.EventRecord) (RunEventUpdate, error) {
	attributes := make(map[string]eventAttribute, len(event.GetAttributes()))
	for name, attribute := range event.GetAttributes() {
		switch v := attribute.GetValue().(type) {
		case *spb.EventAttributeValue_Text:
			attributes[name] = eventAttribute{"string", v.Text}
		case *spb.EventAttributeValue_Integer:
			attributes[name] = eventAttribute{"int64", strconv.FormatInt(v.Integer, 10)}
		case *spb.EventAttributeValue_Number:
			attributes[name] = eventAttribute{
				"float64",
				strconv.FormatFloat(v.Number, 'g', -1, 64),
			}
		case *spb.EventAttributeValue_Boolean:
			attributes[name] = eventAttribute{"bool", strconv.FormatBool(v.Boolean)}
		}
	}
	body := struct {
		EventID       string                    `json:"event_id"`
		LoggedAtMs    int64                     `json:"logged_at_ms"`
		Name          string                    `json:"name"`
		Level         string                    `json:"level"`
		Message       *string                   `json:"message,omitempty"`
		Step          *int64                    `json:"step,omitempty"`
		AtMetric      *string                   `json:"at_metric,omitempty"`
		AtMetricValue json.Number               `json:"at_metric_value,omitempty"`
		AtTimeMs      *int64                    `json:"at_time_ms,omitempty"`
		Attributes    map[string]eventAttribute `json:"attributes"`
	}{
		EventID: event.GetEventId(), LoggedAtMs: event.GetLoggedAt().AsTime().UnixMilli(),
		Name: event.GetName(), Message: event.Message,
		Level:      strings.TrimPrefix(event.GetLevel().String(), "EVENT_LEVEL_"),
		Attributes: attributes,
	}
	switch anchor := event.GetAnchor().(type) {
	case *spb.EventRecord_Step:
		body.Step = &anchor.Step
	case *spb.EventRecord_Metric:
		body.AtMetric = &anchor.Metric.Name
		body.AtMetricValue = json.Number(strconv.FormatFloat(anchor.Metric.Value, 'g', -1, 64))
	case *spb.EventRecord_Time:
		atTimeMs := anchor.Time.AsTime().UnixMilli()
		body.AtTimeMs = &atTimeMs
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("filestream: failed to serialize event: %v", err)
	}
	return RunEventUpdate(encoded), nil
}

func (u RunEventUpdate) Apply(ctx UpdateContext) error {
	ctx.MakeRequest(&FileStreamRequest{RunEvents: []string{string(u)}})
	return nil
}
