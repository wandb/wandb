package evaltables

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"

	"google.golang.org/protobuf/encoding/protodelim"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// writeCESRowsFile encodes the rows in a W&B rows file into a new CES rows
// file next to it, one row's CES JSON per line, and returns its path and
// number of rows. It removes the CES rows file on error.
//
// CES row JSON is compact, so it never contains a newline.
func writeCESRowsFile(
	ctx context.Context,
	encoder *rowEncoder,
	wandbRowsPath string,
) (string, int, error) {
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

	nrows, err := writeCESRows(file, encoder.encodeRows(wandbRows(ctx, gzReader)))
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = cesRowsFileWriteError(closeErr)
	}
	if err != nil {
		return "", 0, errors.Join(err, removeCESRowsFile(file.Name()))
	}
	return file.Name(), nrows, nil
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

func removeCESRowsFile(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("evaltables: failed to remove CES rows file: %v", err)
	}
	return nil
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
	return fmt.Errorf("evaltables: failed to read W&B rows file: %v", err)
}
