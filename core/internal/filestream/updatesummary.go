package filestream

import (
	"github.com/wandb/wandb/core/internal/runsummary"
)

// SummaryUpdate contains updates to a run's summary.
type SummaryUpdate struct {
	Updates *runsummary.Updates

	// FinalSummary is the optional serialized summary at exit, including
	// values ordinarily omitted because they come from history.
	FinalSummary []byte `json:"-"`
}

func (u *SummaryUpdate) Apply(ctx UpdateContext) error {
	ctx.MakeRequest(&FileStreamRequest{
		SummaryUpdates: u.Updates,
		finalSummary:   u.FinalSummary,
	})
	return nil
}
