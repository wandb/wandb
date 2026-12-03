package filestream

// FilesUploadedUpdate signals that a run file's contents were uploaded.
//
// This is used in some deployments where the backend is not notified when
// files finish uploading.
type FilesUploadedUpdate struct {
	// The path to the file, relative to the run's files directory.
	RelativePath string

	// OnAcknowledged is called at most once, when the original filestream
	// endpoint accepts the POST reporting this file. A successful POST to a
	// different endpoint does not call it.
	//
	// The callback runs on the filestream's transmit goroutine, so it must not
	// block for long or call [FileStream.StreamUpdate].
	OnAcknowledged func() `json:"-"`
}

func (u *FilesUploadedUpdate) Apply(ctx UpdateContext) error {
	req := &FileStreamRequest{
		UploadedFiles: map[string]struct{}{
			u.RelativePath: {},
		},
	}

	if u.OnAcknowledged != nil {
		req.UploadedFilesCallbacks = []func(){u.OnAcknowledged}
	}

	ctx.MakeRequest(req)

	return nil
}
