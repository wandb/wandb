package filestream

import "github.com/wandb/wandb/core/internal/runsummary"

// SummaryUpdate contains changes to a run's summary.
type SummaryUpdate struct {
	Updates *runsummary.Updates

	// Snapshot is the optional full summary at exit, including these updates.
	Snapshot []byte `json:"-"`
}

func (u *SummaryUpdate) Apply(ctx UpdateContext) error {
	if !u.Updates.IsEmpty() {
		ctx.MakeRequest(&FileStreamRequest{Summary: u})
	}
	return nil
}

func (u *SummaryUpdate) merge(next *SummaryUpdate) *SummaryUpdate {
	if next == nil {
		return u
	}
	if u == nil || u.Updates == nil {
		return next
	}

	u.Updates.Merge(next.Updates)
	// Only the latest update can have a snapshot that covers all changes.
	u.Snapshot = next.Snapshot
	return u
}
