package evaltables

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Khan/genqlient/graphql"
	"github.com/google/uuid"

	ces "github.com/wandb/cwevals-go"
	"github.com/wandb/cwevals-go/option"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/evaltables/media"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runbranch"
	"github.com/wandb/wandb/core/internal/runfiles"
	"github.com/wandb/wandb/core/internal/runwork"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/wboperation"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const (
	// maxRequestBodyBytes is CES's request body limit.
	maxRequestBodyBytes = 16 << 20

	// targetRowBatchBytes is the size above which a row append request body
	// is split, so we leave headroom below CES's 16 MiB request limit.
	targetRowBatchBytes = 8 << 20

	maxRowsPerBatch = 10_000

	rowBatchPrefix = `{"rows":[`
	rowBatchSuffix = `]}`

	idempotencyKeyVersion = "v3"
)

type Uploader struct {
	extraWork     runwork.ExtraWork
	graphqlClient graphql.Client
	logger        *observability.CoreLogger
	operations    *wboperation.WandbOperations
	runfiles      runfiles.Uploader

	// wg tracks the uploads that HandleRequest started.
	wg sync.WaitGroup

	// evalTables returns the CES client, creating it on first use.
	evalTables func() (*ces.EvalTableService, error)

	// scopeMu guards scopeID.
	scopeMu sync.Mutex

	// scopeID is the run's project's internal ID, or empty if not yet fetched.
	scopeID string
}

type UploaderParams struct {
	CredentialProvider api.CredentialProvider
	ExtraWork          runwork.ExtraWork
	GraphqlClient      graphql.Client
	Logger             *observability.CoreLogger
	Operations         *wboperation.WandbOperations
	RunfilesUploader   runfiles.Uploader
	Settings           *settings.Settings
}

func NewUploader(params UploaderParams) *Uploader {
	return &Uploader{
		extraWork:     params.ExtraWork,
		graphqlClient: params.GraphqlClient,
		logger:        params.Logger,
		operations:    params.Operations,
		runfiles:      params.RunfilesUploader,
		evalTables: sync.OnceValues(func() (*ces.EvalTableService, error) {
			return NewEvalTableService(
				params.CredentialProvider,
				params.Logger.Logger,
				params.Settings,
			)
		}),
	}
}

// usageError is a problem with a request's table, which the user can fix.
type usageError struct{ error }

// IsUsageError reports whether err is a problem with the table in an
// upload request, rather than a failure to upload it.
func IsUsageError(err error) bool {
	return errors.As(err, &usageError{})
}

// EncodedTable is an EvalTable that has been validated and encoded for
// CES.
type EncodedTable struct {
	name    string
	runPath runbranch.RunPath
	columns ces.EvalTableColumnNewParams
	cesRows [][]byte
}

// Encode validates an EvalTable of the run at runPath and encodes its rows.
//
// Errors in the table satisfy IsUsageError.
func Encode(
	data *spb.EvalTableData,
	runPath runbranch.RunPath,
) (*EncodedTable, error) {
	columns, encoder, err := encodeColumns(data, runPath)
	if err != nil {
		return nil, usageError{err}
	}

	cesRows, err := encoder.encodeRows(data.GetRows())
	if err != nil {
		return nil, usageError{err}
	}

	return &EncodedTable{
		name:    data.GetName(),
		runPath: runPath,
		columns: columns,
		cesRows: cesRows,
	}, nil
}

// encodeColumns returns the CES request declaring the table's columns and
// the encoder for its rows.
//
// It checks that the columns have known types and unique names, and that
// their CES request fits CES's size limit, so that an invalid table fails
// before any CES request.
func encodeColumns(
	data *spb.EvalTableData,
	runPath runbranch.RunPath,
) (ces.EvalTableColumnNewParams, *rowEncoder, error) {
	encoder := &rowEncoder{mediaConverter: &media.Converter{RunPath: runPath}}

	fields, err := encodeFields(encoder, data.GetDatasetFields())
	if err != nil {
		return ces.EvalTableColumnNewParams{}, nil, err
	}

	scorers, err := encodeScorers(encoder, data.GetScorers())
	if err != nil {
		return ces.EvalTableColumnNewParams{}, nil, err
	}

	columns := ces.EvalTableColumnNewParams{
		DatasetFields: ces.F(fields),
		Scorers:       ces.F(scorers),
	}

	body, err := columns.MarshalJSON()
	if err != nil {
		return ces.EvalTableColumnNewParams{}, nil,
			fmt.Errorf("failed to encode columns: %v", err)
	}
	if len(body) >= maxRequestBodyBytes {
		return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
			"columns request is %d bytes, must be under %d",
			len(body), maxRequestBodyBytes)
	}

	return columns, encoder, nil
}

// encodeFields checks the table's dataset fields, adds their input and
// output columns to encoder, and returns their CES declarations.
func encodeFields(
	encoder *rowEncoder,
	fields []*spb.EvalTableField,
) ([]ces.EvalTableColumnNewParamsDatasetField, error) {
	type fieldKey struct {
		source spb.EvalTableField_Source
		name   string
	}
	fieldKeys := make(map[fieldKey]bool)
	params := make([]ces.EvalTableColumnNewParamsDatasetField, 0, len(fields))

	for _, field := range fields {
		key := fieldKey{field.GetSource(), field.GetName()}
		source, sourceOK := cesFieldSources[field.GetSource()]
		valueType, valueTypeOK := cesFieldValueTypes[field.GetValueType()]
		mediaType := field.GetWandbMediaType()
		extensionType, isKnownMediaType := media.ExtensionType(mediaType)

		switch {
		case !sourceOK:
			return nil, fmt.Errorf(
				"field %q has unknown source %v",
				field.GetName(), field.GetSource())
		case !valueTypeOK:
			return nil, fmt.Errorf(
				"field %q has unknown value type %v",
				field.GetName(), field.GetValueType())
		case mediaType != "" && !isKnownMediaType:
			return nil, fmt.Errorf(
				"field %q has unknown media type %q",
				field.GetName(), mediaType)
		case mediaType != "" &&
			field.GetValueType() != spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON:
			return nil, fmt.Errorf(
				"media field %q has value type %v, must be %v",
				field.GetName(), field.GetValueType(),
				spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON)
		case fieldKeys[key]:
			return nil, fmt.Errorf("duplicate %s field %q", source, field.GetName())
		}
		fieldKeys[key] = true

		fieldParams := ces.EvalTableColumnNewParamsDatasetField{
			Name:      ces.F(field.GetName()),
			Source:    ces.F(source),
			ValueType: ces.F(valueType),
		}
		if isKnownMediaType {
			fieldParams.ExtensionType = ces.F(extensionType)
			fieldParams.ExtensionSchemaVersion = ces.F(int64(media.SchemaVersion))
		}
		params = append(params, fieldParams)

		column := rowColumn{
			name:      field.GetName(),
			valueType: field.GetValueType(),
			mediaType: mediaType,
		}
		if field.GetSource() == spb.EvalTableField_SOURCE_INPUT {
			encoder.inputs = append(encoder.inputs, column)
		} else {
			encoder.outputs = append(encoder.outputs, column)
		}
	}

	return params, nil
}

// encodeScorers checks the table's scorers, adds their score columns to
// encoder, and returns their CES declarations.
func encodeScorers(
	encoder *rowEncoder,
	scorers []*spb.EvalTableScorer,
) ([]ces.EvalTableColumnNewParamsScorer, error) {
	names := make(map[string]bool)
	params := make([]ces.EvalTableColumnNewParamsScorer, 0, len(scorers))

	for _, scorer := range scorers {
		valueType, valueTypeOK := cesScorerValueTypes[scorer.GetValueType()]

		switch {
		case !valueTypeOK:
			return nil, fmt.Errorf(
				"scorer %q has unsupported value type %v",
				scorer.GetName(), scorer.GetValueType())
		case names[scorer.GetName()]:
			return nil, fmt.Errorf("duplicate scorer %q", scorer.GetName())
		}
		names[scorer.GetName()] = true

		params = append(params, ces.EvalTableColumnNewParamsScorer{
			Name:      ces.F(scorer.GetName()),
			ValueType: ces.F(valueType),
		})
		encoder.scores = append(encoder.scores, rowColumn{
			name:      scorer.GetName(),
			valueType: scorer.GetValueType(),
		})
	}

	return params, nil
}

// Upload creates an EvalTable in CES, adds its columns and rows,
// and cuts a version.
func (u *Uploader) Upload(
	ctx context.Context,
	table *EncodedTable,
) (*spb.UploadEvalTableResponse, error) {
	evalTables, err := u.evalTables()
	if err != nil {
		return nil, err
	}

	scopeID, err := u.projectScopeID(ctx, table.runPath)
	if err != nil {
		return nil, err
	}

	upload := &tableUpload{
		evalTables: evalTables,
		scopeID:    scopeID,
		keys:       newIdempotencyKeys(),
	}

	created, err := upload.create(ctx, table)
	if err != nil {
		return nil, err
	}
	if err := upload.addRows(ctx, table, u.newProgress(ctx)); err != nil {
		return nil, err
	}
	version, err := upload.cutVersion(ctx)
	if err != nil {
		return nil, err
	}

	return &spb.UploadEvalTableResponse{
		EvaluationId:        created.EvaluationID,
		EvaluationVersionId: version.EvaluationVersionID,
		DatasetId:           created.DatasetID,
		DatasetVersionId:    version.DatasetVersionID,
	}, nil
}

// newProgress returns the progress of the upload's operation, or nil if
// it can't, in which case the upload reports no progress.
func (u *Uploader) newProgress(ctx context.Context) *wboperation.WandbProgress {
	progress, err := wboperation.Get(ctx).NewProgress()
	if err != nil {
		u.logger.Error("evaltables: no upload progress", "error", err)
	}
	return progress
}

// tableUpload makes the CES requests of one Upload.
type tableUpload struct {
	evalTables *ces.EvalTableService
	scopeID    string
	keys       idempotencyKeys

	// evaluationID is the created EvalTable's ID, set by create.
	evaluationID string
}

// create creates the EvalTable in CES and adds its columns.
func (t *tableUpload) create(
	ctx context.Context,
	table *EncodedTable,
) (*ces.EvalTableNewResponse, error) {
	created, err := t.evalTables.New(
		ctx,
		ces.EvalTableNewParams{ScopeID: ces.F(t.scopeID), Name: ces.F(table.name)},
		t.keys.option("create"),
	)
	if err != nil {
		return nil, fmt.Errorf("evaltables: failed to create EvalTable: %v", err)
	}
	t.evaluationID = created.EvaluationID

	columns := table.columns
	columns.ScopeID = ces.F(t.scopeID)
	_, err = t.evalTables.Columns.New(
		ctx,
		t.evaluationID,
		columns,
		t.keys.option("columns"),
	)
	if err != nil {
		return nil, fmt.Errorf("evaltables: failed to add columns: %v", err)
	}

	return created, nil
}

// addRows adds the table's rows in batches, reporting them to progress.
func (t *tableUpload) addRows(
	ctx context.Context,
	table *EncodedTable,
	progress *wboperation.WandbProgress,
) error {
	totalRows := len(table.cesRows)
	rowsDone := 0
	for i, batch := range rowBatches(table.cesRows) {
		_, err := t.evalTables.Rows.Add(
			ctx,
			t.evaluationID,
			ces.EvalTableRowAddParams{ScopeID: ces.F(t.scopeID)},
			t.keys.option(fmt.Sprintf("rows-%d", i)),
			// The rows are already JSON, so send them without decoding them
			// into the CES SDK's types.
			option.WithRequestBody("application/json", batch.body),
		)
		if err != nil {
			return fmt.Errorf("evaltables: failed to add rows: %v", err)
		}

		rowsDone += batch.rows
		progress.SetUnitsOfTotal(rowsDone, totalRows, "rows")
	}
	return nil
}

func (t *tableUpload) cutVersion(
	ctx context.Context,
) (*ces.EvalTableVersionNewResponse, error) {
	version, err := t.evalTables.Versions.New(
		ctx,
		t.evaluationID,
		ces.EvalTableVersionNewParams{ScopeID: ces.F(t.scopeID)},
		t.keys.option("version"),
	)
	if err != nil {
		return nil, fmt.Errorf("evaltables: failed to cut version: %v", err)
	}
	return version, nil
}

// projectScopeID returns the internal ID of the run's project.
func (u *Uploader) projectScopeID(
	ctx context.Context,
	runPath runbranch.RunPath,
) (string, error) {
	u.scopeMu.Lock()
	scopeID := u.scopeID
	u.scopeMu.Unlock()

	if scopeID != "" {
		return scopeID, nil
	}

	// Concurrent uploads may look up the ID more than once; that's harmless.
	response, err := gql.ProjectInternalID(
		ctx,
		u.graphqlClient,
		runPath.Entity,
		runPath.Project,
	)
	if err != nil {
		return "", fmt.Errorf("evaltables: failed to look up project: %v", err)
	}

	project := response.GetProject()
	if project == nil || project.GetInternalId() == "" {
		return "", fmt.Errorf(
			"evaltables: project %s/%s not found",
			runPath.Entity,
			runPath.Project,
		)
	}

	scopeID = project.GetInternalId()

	u.scopeMu.Lock()
	u.scopeID = scopeID
	u.scopeMu.Unlock()

	return scopeID, nil
}

type rowBatch struct {
	body []byte
	rows int
}

// rowBatches groups JSON-encoded rows into row append request bodies.
//
// Each body has at most maxRowsPerBatch rows and is at most
// targetRowBatchBytes, unless it has a single larger row.
func rowBatches(cesRows [][]byte) []rowBatch {
	var batches []rowBatch
	var body bytes.Buffer
	nrows := 0

	flush := func() {
		body.WriteString(rowBatchSuffix)
		batches = append(batches, rowBatch{
			body: bytes.Clone(body.Bytes()),
			rows: nrows,
		})
		body.Reset()
		nrows = 0
	}

	for _, row := range cesRows {
		if nrows > 0 &&
			(nrows >= maxRowsPerBatch ||
				body.Len()+1+len(row)+len(rowBatchSuffix) > targetRowBatchBytes) {
			flush()
		}

		if nrows == 0 {
			body.WriteString(rowBatchPrefix)
		} else {
			body.WriteByte(',')
		}
		body.Write(row)
		nrows++
	}

	if nrows > 0 {
		flush()
	}

	return batches
}

type idempotencyKeys struct {
	prefix string
}

// newIdempotencyKeys derives CES idempotency keys for one EvalTable upload.
//
// The keys share a random ID, so that retries within the upload reuse the
// CES resources it already created, and separate uploads never collide.
// Uploads can't key on where the table is logged: in shared mode, writers
// to the same run can log the same key at the same step.
//
// CES replays a create, row append, or version request with the same key,
// and rejects one with the same key but a different body. Repeating an
// identical column declaration is a no-op.
func newIdempotencyKeys() idempotencyKeys {
	return idempotencyKeys{
		prefix: fmt.Sprintf(
			"wandb-eval-table-%s-%s",
			idempotencyKeyVersion,
			uuid.Must(uuid.NewV7()),
		),
	}
}

func (k idempotencyKeys) option(operation string) option.RequestOption {
	return option.WithHeader("Idempotency-Key", k.prefix+"-"+operation)
}
