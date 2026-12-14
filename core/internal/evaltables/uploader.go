package evaltables

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"sync"

	"github.com/Khan/genqlient/graphql"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protodelim"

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

	// idempotencyKeyVersion is part of every idempotency key.
	//
	// Changing it, or how requests are encoded (including where row batches
	// split), breaks syncing an offline run that an older client partly
	// uploaded: CES rejects the table's version ID under a new key with 409
	// already_exists, and a changed body under the same key with 409
	// idempotency_key_reuse.
	idempotencyKeyVersion = "v3"
)

type Uploader struct {
	cesEnabled    func() bool
	extraWork     runwork.ExtraWork
	graphqlClient graphql.Client
	logger        *observability.CoreLogger
	operations    *wboperation.WandbOperations
	printer       *observability.Printer
	runfiles      runfiles.Uploader
	settings      *settings.Settings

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
	// CESEnabled reports whether the server supports CES EvalTables.
	CESEnabled func() bool

	CredentialProvider api.CredentialProvider
	ExtraWork          runwork.ExtraWork
	GraphqlClient      graphql.Client
	Logger             *observability.CoreLogger
	Operations         *wboperation.WandbOperations
	Printer            *observability.Printer
	RunfilesUploader   runfiles.Uploader
	Settings           *settings.Settings
}

func NewUploader(params UploaderParams) *Uploader {
	return &Uploader{
		cesEnabled:    params.CESEnabled,
		extraWork:     params.ExtraWork,
		graphqlClient: params.GraphqlClient,
		logger:        params.Logger,
		operations:    params.Operations,
		printer:       params.Printer,
		runfiles:      params.RunfilesUploader,
		settings:      params.Settings,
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

	// nrows is the number of rows in the table.
	nrows int

	// evaluationVersionID is the ID that the table's first version gets.
	evaluationVersionID string

	// cesRows is the CES JSON of the table's inline rows.
	cesRows [][]byte

	// cesRowsPath is the CES rows file: a temporary file of the CES JSON of
	// the table's W&B rows file, if it has one, so that uploading neither holds
	// those rows' JSON in memory nor encodes them again.
	cesRowsPath string
}

// rows returns each of the table's rows' CES JSON.
func (t *EncodedTable) rows() iter.Seq2[[]byte, error] {
	if t.cesRowsPath != "" {
		return cesRowsFromFile(t.cesRowsPath)
	}

	return func(yield func([]byte, error) bool) {
		for _, row := range t.cesRows {
			if !yield(row, nil) {
				return
			}
		}
	}
}

// Close removes the table's CES rows file, if it has one.
func (t *EncodedTable) Close() error {
	if t.cesRowsPath == "" {
		return nil
	}
	return removeCESRowsFile(t.cesRowsPath)
}

func removeCESRowsFile(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("evaltables: failed to remove CES rows file: %v", err)
	}
	return nil
}

// EvaluationVersionID is the ID that the table's first version gets.
func (t *EncodedTable) EvaluationVersionID() string {
	return t.evaluationVersionID
}

// Encode validates an EvalTable of the run at runPath, encodes its rows,
// and picks the ID of its first version.
//
// It encodes every row, so that an invalid table fails before Create
// writes anything to CES. The caller must Close the returned table.
//
// Errors in the table satisfy IsUsageError. Cancelling ctx stops reading a
// W&B rows file.
func Encode(
	ctx context.Context,
	data *spb.EvalTableData,
	runPath runbranch.RunPath,
) (*EncodedTable, error) {
	wandbRowsPath := data.GetWandbRowsFilePath()
	if len(data.GetRows()) > 0 && wandbRowsPath != "" {
		return nil, errors.New("evaltables: request has both rows and a W&B rows file")
	}

	columns, encoder, err := encodeColumns(data, runPath)
	if err != nil {
		return nil, usageError{err}
	}

	evaluationVersionID, err := newEvaluationVersionID()
	if err != nil {
		return nil, err
	}

	table := &EncodedTable{
		name:                data.GetName(),
		runPath:             runPath,
		columns:             columns,
		evaluationVersionID: evaluationVersionID,
	}

	if wandbRowsPath != "" {
		table.cesRowsPath, table.nrows, err =
			writeCESRowsFile(ctx, encoder, wandbRowsPath)
		if err != nil {
			return nil, err
		}
		return table, nil
	}

	for rowJSON, err := range encoder.encodeRows(inlineRows(data.GetRows())) {
		if err != nil {
			return nil, err
		}
		table.cesRows = append(table.cesRows, rowJSON)
	}
	table.nrows = len(table.cesRows)
	return table, nil
}

// inlineRows returns rows as an iterator for rowEncoder.encodeRows.
func inlineRows(
	rows []*spb.EvalTableRow,
) iter.Seq2[*spb.EvalTableRow, error] {
	return func(yield func(*spb.EvalTableRow, error) bool) {
		for _, row := range rows {
			if !yield(row, nil) {
				return
			}
		}
	}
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

// writeCESRowsFile encodes the rows in a W&B rows file into a new CES rows
// file next to it, one row's CES JSON per line, and returns its path and
// number of rows. It removes the CES rows file on error.
//
// CES row JSON is compact, so it never contains a newline.
func writeCESRowsFile(
	ctx context.Context,
	encoder *rowEncoder,
	wandbRowsPath string,
) (cesRowsPath string, nrows int, err error) {
	wandbRowsFile, err := os.Open(wandbRowsPath)
	if err != nil {
		return "", 0, wandbRowsFileError(err)
	}
	defer func() { _ = wandbRowsFile.Close() }()
	gzReader, err := gzip.NewReader(wandbRowsFile)
	if err != nil {
		return "", 0, wandbRowsFileError(err)
	}
	defer func() { _ = gzReader.Close() }()

	file, err := os.CreateTemp(
		filepath.Dir(wandbRowsPath), "wandb-eval-table-*.ces-rows.jsonl")
	if err != nil {
		return "", 0, fmt.Errorf("evaltables: failed to create CES rows file: %v", err)
	}
	defer func() {
		if closeErr := file.Close(); err == nil && closeErr != nil {
			err = cesRowsFileWriteError(closeErr)
		}
		if err != nil {
			err = errors.Join(err, removeCESRowsFile(file.Name()))
			cesRowsPath, nrows = "", 0
		}
	}()

	nrows, err = writeCESRows(file, encoder.encodeRows(wandbRows(ctx, gzReader)))
	return file.Name(), nrows, err
}

// writeCESRows writes each row's CES JSON on its own line and returns the
// number of rows.
func writeCESRows(w io.Writer, rows iter.Seq2[[]byte, error]) (int, error) {
	writer := bufio.NewWriter(w)
	nrows := 0
	for rowJSON, err := range rows {
		if err != nil {
			return 0, err
		}
		if _, err := writer.Write(rowJSON); err != nil {
			return 0, cesRowsFileWriteError(err)
		}
		if err := writer.WriteByte('\n'); err != nil {
			return 0, cesRowsFileWriteError(err)
		}
		nrows++
	}
	if err := writer.Flush(); err != nil {
		return 0, cesRowsFileWriteError(err)
	}
	return nrows, nil
}

func cesRowsFileWriteError(err error) error {
	return fmt.Errorf("evaltables: failed to write CES rows file: %v", err)
}

// cesRowsFromFile returns the rows in a CES rows file.
func cesRowsFromFile(path string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		file, err := os.Open(path)
		if err != nil {
			yield(nil, fmt.Errorf("evaltables: failed to read CES rows file: %v", err))
			return
		}
		defer func() { _ = file.Close() }()

		reader := bufio.NewReader(file)
		for {
			line, err := reader.ReadBytes('\n')
			switch {
			case errors.Is(err, io.EOF) && len(line) == 0:
				return
			case err != nil:
				yield(nil, fmt.Errorf("evaltables: failed to read CES rows file: %v", err))
				return
			case !yield(line[:len(line)-1], nil):
				return
			}
		}
	}
}

// Create creates an EvalTable in CES and adds its columns.
//
// Call Finish on the result to add the table's rows and cut its version.
func (u *Uploader) Create(
	ctx context.Context,
	table *EncodedTable,
) (*CreatedTable, error) {
	evalTables, err := u.evalTables()
	if err != nil {
		return nil, err
	}

	scopeID, err := u.projectScopeID(ctx, table.runPath)
	if err != nil {
		return nil, err
	}

	created := &CreatedTable{
		logger:     u.logger,
		evalTables: evalTables,
		scopeID:    scopeID,
		keys:       newIdempotencyKeys(table.evaluationVersionID),
		table:      table,
	}
	if err := created.create(ctx); err != nil {
		return nil, err
	}
	return created, nil
}

// CreatedTable is an EvalTable created in CES with its columns, whose
// rows and version Finish adds.
type CreatedTable struct {
	// EvaluationID and DatasetID are the IDs that CES gave the table.
	EvaluationID string
	DatasetID    string

	logger     *observability.CoreLogger
	evalTables *ces.EvalTableService
	scopeID    string
	keys       idempotencyKeys
	table      *EncodedTable
}

// Finish adds the table's rows in batches and cuts its version.
//
// It reports progress to the operation in ctx, if any.
func (c *CreatedTable) Finish(ctx context.Context) error {
	if err := c.addRows(ctx, c.newProgress(ctx)); err != nil {
		return err
	}
	return c.cutVersion(ctx)
}

// newProgress returns the progress of the upload's operation, or nil if
// it can't, in which case the upload reports no progress.
func (c *CreatedTable) newProgress(ctx context.Context) *wboperation.WandbProgress {
	progress, err := wboperation.Get(ctx).NewProgress()
	if err != nil {
		c.logger.Error("evaltables: no upload progress", "error", err)
	}
	return progress
}

// create creates the EvalTable in CES and adds its columns.
func (c *CreatedTable) create(ctx context.Context) error {
	created, err := c.evalTables.New(
		ctx,
		ces.EvalTableNewParams{
			ScopeID:             ces.F(c.scopeID),
			Name:                ces.F(c.table.name),
			EvaluationVersionID: ces.F(c.table.evaluationVersionID),
		},
		c.keys.option("create"),
	)
	if err != nil {
		return fmt.Errorf("evaltables: failed to create EvalTable: %v", err)
	}
	c.EvaluationID = created.EvaluationID
	c.DatasetID = created.DatasetID

	columns := c.table.columns
	columns.ScopeID = ces.F(c.scopeID)
	_, err = c.evalTables.Columns.New(
		ctx,
		c.EvaluationID,
		columns,
		c.keys.option("columns"),
	)
	if err != nil {
		return fmt.Errorf("evaltables: failed to add columns: %v", err)
	}

	return nil
}

// addRows adds the table's rows in batches, reporting them to progress.
func (c *CreatedTable) addRows(
	ctx context.Context,
	progress *wboperation.WandbProgress,
) error {
	rowsDone := 0
	batchIndex := 0
	for batch, err := range rowBatches(c.table.rows()) {
		if err != nil {
			return err
		}

		if _, err := c.evalTables.Rows.Add(
			ctx,
			c.EvaluationID,
			ces.EvalTableRowAddParams{ScopeID: ces.F(c.scopeID)},
			c.keys.option(fmt.Sprintf("rows-%d", batchIndex)),
			// The rows are already JSON, so send them without decoding them
			// into the CES SDK's types.
			option.WithRequestBody("application/json", batch.body),
		); err != nil {
			return fmt.Errorf("evaltables: failed to add rows: %v", err)
		}
		batchIndex++

		rowsDone += batch.rows
		progress.SetUnitsOfTotal(rowsDone, c.table.nrows, "rows")
	}
	return nil
}

// cutVersion cuts the table's first version, which CES must name with the
// table's evaluation version ID.
func (c *CreatedTable) cutVersion(ctx context.Context) error {
	version, err := c.evalTables.Versions.New(
		ctx,
		c.EvaluationID,
		ces.EvalTableVersionNewParams{ScopeID: ces.F(c.scopeID)},
		c.keys.option("version"),
	)
	if err != nil {
		return fmt.Errorf("evaltables: failed to cut version: %v", err)
	}
	if version.EvaluationVersionID != c.table.evaluationVersionID {
		return fmt.Errorf(
			"evaltables: CES named the version %q instead of %q",
			version.EvaluationVersionID,
			c.table.evaluationVersionID,
		)
	}
	return nil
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

// maxWandbRowBytes limits the size of a row in a W&B rows file.
//
// It's larger than CES's request limit because a row's proto can be larger
// than its CES JSON, such as for many small numbers. rowEncoder checks the
// CES JSON's size.
const maxWandbRowBytes = 64 << 20

// wandbRows returns the rows in a W&B rows file, given its decompressed
// contents: EvalTableRow messages, each preceded by its size as a varint.
func wandbRows(
	ctx context.Context,
	rowsFile io.Reader,
) iter.Seq2[*spb.EvalTableRow, error] {
	return func(yield func(*spb.EvalTableRow, error) bool) {
		reader := bufio.NewReader(rowsFile)
		for {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}

			row := &spb.EvalTableRow{}
			err := protodelim.UnmarshalOptions{MaxSize: maxWandbRowBytes}.
				UnmarshalFrom(reader, row)
			switch {
			case errors.Is(err, io.EOF):
				return
			case err != nil:
				yield(nil, wandbRowsFileError(err))
				return
			case !yield(row, nil):
				return
			}
		}
	}
}

func wandbRowsFileError(err error) error {
	return fmt.Errorf("evaltables: failed to read W&B rows file: %w", err)
}

type rowBatch struct {
	body []byte
	rows int
}

// rowBatches groups JSON-encoded rows into row append request bodies.
//
// Each body has at most maxRowsPerBatch rows and is at most
// targetRowBatchBytes, unless it has a single larger row.
// It stops after the first error from rows.
func rowBatches(rows iter.Seq2[[]byte, error]) iter.Seq2[rowBatch, error] {
	return func(yield func(rowBatch, error) bool) {
		var batch rowBatchBuilder

		for row, err := range rows {
			if err != nil {
				yield(rowBatch{}, err)
				return
			}

			if !batch.fits(row) {
				if !yield(batch.take(), nil) {
					return
				}
			}
			batch.add(row)
		}

		if batch.nrows > 0 {
			yield(batch.take(), nil)
		}
	}
}

// rowBatchBuilder accumulates rows into a row append request body.
type rowBatchBuilder struct {
	body  bytes.Buffer
	nrows int
}

// fits reports whether row can be added to the batch.
// Any row fits in an empty batch.
func (b *rowBatchBuilder) fits(row []byte) bool {
	return b.nrows == 0 ||
		(b.nrows < maxRowsPerBatch &&
			b.body.Len()+1+len(row)+len(rowBatchSuffix) <= targetRowBatchBytes)
}

// add appends row to the batch.
func (b *rowBatchBuilder) add(row []byte) {
	if b.nrows == 0 {
		b.body.WriteString(rowBatchPrefix)
	} else {
		b.body.WriteByte(',')
	}
	b.body.Write(row)
	b.nrows++
}

// take returns the batch and resets the builder. The batch must be nonempty.
func (b *rowBatchBuilder) take() rowBatch {
	b.body.WriteString(rowBatchSuffix)
	batch := rowBatch{body: bytes.Clone(b.body.Bytes()), rows: b.nrows}
	b.body.Reset()
	b.nrows = 0
	return batch
}

// newEvaluationVersionID returns an ID for an EvalTable's first version, so
// that the ID a marker references doesn't depend on CES's response.
func newEvaluationVersionID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("evaltables: failed to generate evaluation version ID: %v", err)
	}
	return id.String(), nil
}

type idempotencyKeys struct {
	prefix string
}

// newIdempotencyKeys derives CES idempotency keys for uploading the
// EvalTable whose first version is named evaluationVersionID.
//
// Keying on the version's random ID makes retries within the upload, and a
// repeated `wandb sync` of an offline run, reuse the CES resources already
// created, while separate tables never collide. A retry must send the ID
// under the same key: CES rejects a known ID under a new key, rather than
// returning the existing table. Uploads can't key on where the table is
// logged: in shared mode, writers to the same run can log the same key at
// the same step.
//
// CES replays a create, row append, or version request with the same key,
// and rejects one with the same key but a different body. Repeating an
// identical column declaration is a no-op.
func newIdempotencyKeys(evaluationVersionID string) idempotencyKeys {
	return idempotencyKeys{
		prefix: fmt.Sprintf(
			"wandb-eval-table-%s-%s",
			idempotencyKeyVersion,
			evaluationVersionID,
		),
	}
}

func (k idempotencyKeys) option(operation string) option.RequestOption {
	return option.WithHeader("Idempotency-Key", k.prefix+"-"+operation)
}
