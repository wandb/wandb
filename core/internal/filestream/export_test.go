package filestream

var (
	MergeForTest                 = (*FileStreamState).merge
	DecodeProtobufRequestForTest = decodeProtobufRequest
	HistoryUploadProtoForTest    = (*FileStreamRequestJSON).toProto
)

func ApplyHistoryForTest(update *HistoryUpdate, ctx UpdateContext, typed bool) error {
	ctx.typedHistory = typed
	return update.Apply(ctx)
}

func HistorySenderForTest(
	fs FileStream,
	typed bool,
) func(*FileStreamRequestJSON, chan<- map[string]any) error {
	stream := fs.(*fileStream)
	stream.typedHistoryEnabled = typed
	stream.path = "files/entity/project/run/file_stream"
	return stream.send
}
