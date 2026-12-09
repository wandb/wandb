package filestream

// UploadAcknowledgment identifies the version of a file reported in an accepted POST.
type UploadAcknowledgment struct {
	RelativePath string

	// Version is a per-file counter assigned to a successful upload. A newer
	// upload can finish while the earlier filestream POST is still in flight.
	// Cleanup ignores the older acknowledgment so it cannot delete the newer
	// file before its upload has been acknowledged.
	Version uint64
}

// UploadAcknowledger receives acknowledgments of the original filestream POST.
// Implementations must enqueue work and return without waiting for it.
type UploadAcknowledger interface {
	AcknowledgeUploads([]UploadAcknowledgment)
}

// FilesUploadedUpdate signals that a run file's contents were uploaded.
//
// This is used in some deployments where the backend is not notified when
// files finish uploading.
type FilesUploadedUpdate struct {
	// The path to the file, relative to the run's files directory.
	RelativePath string

	// UploadVersion requests an acknowledgment for this upload if non-nil.
	UploadVersion *uint64
}

func (u *FilesUploadedUpdate) Apply(ctx UpdateContext) error {
	var acks []UploadAcknowledgment
	if u.UploadVersion != nil {
		acks = []UploadAcknowledgment{{u.RelativePath, *u.UploadVersion}}
	}

	ctx.MakeRequest(&FileStreamRequest{
		UploadedFiles: map[string]struct{}{
			u.RelativePath: {},
		},
		uploadAcks: acks,
	})

	return nil
}
