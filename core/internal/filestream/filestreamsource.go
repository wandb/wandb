package filestream

// FileStreamSource is a value for the X-Wandb-Sync-Source header.
//
// The header is used for telemetry and helps distinguish different run upload
// use-cases.
type FileStreamSource string

const SourceHeader = "X-Wandb-Sync-Source"

const (
	// SourceOnlineRun is for runs uploaded through wandb-core's normal path.
	//
	// This is essentially any uploads resulting from `wandb.init()` in Python
	// or an equivalent in one of the other, experimental clients.
	SourceOnlineRun FileStreamSource = "online-run"

	// SourceSync is for runs uploaded with `wandb sync`.
	SourceSync FileStreamSource = "wandb-sync"
)
