package filestream

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// RunEventUpdate contains a structured run event.
type RunEventUpdate struct {
	Record *spb.EventRecord
}

type eventAttribute struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (u *RunEventUpdate) Apply(ctx UpdateContext) error {
	event := u.Record
	attributes := make(map[string]eventAttribute, len(event.GetAttributes()))
	for name, attribute := range event.GetAttributes() {
		switch v := attribute.GetValue().(type) {
		case *spb.EventAttributeValue_StringValue:
			attributes[name] = eventAttribute{"string", v.StringValue}
		case *spb.EventAttributeValue_IntValue:
			attributes[name] = eventAttribute{"int64", strconv.FormatInt(v.IntValue, 10)}
		case *spb.EventAttributeValue_DoubleValue:
			attributes[name] = eventAttribute{
				"float64",
				strconv.FormatFloat(v.DoubleValue, 'g', -1, 64),
			}
		case *spb.EventAttributeValue_BoolValue:
			attributes[name] = eventAttribute{"bool", strconv.FormatBool(v.BoolValue)}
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
		return fmt.Errorf("filestream: failed to serialize event: %v", err)
	}
	ctx.MakeRequest(&FileStreamRequest{RunEvents: []string{string(encoded)}})
	return nil
}
