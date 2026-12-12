package transactionlog_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/transactionlog"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// emptyWandbFile creates an empty .wandb file with a valid header and returns
// its path.
func emptyWandbFile(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "run.wandb")
	writer, err := transactionlog.OpenWriter(path, 0)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	return path
}

func assertUnsupportedVersion(t *testing.T, err error) {
	t.Helper()
	assert.ErrorContains(t, err,
		"a newer wandb version is required to read this file",
	)
}

func Test_ReadAfterWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")

	writer, err := transactionlog.OpenWriter(path, 0)
	require.NoError(t, err)
	require.NoError(t, writer.Write(&spb.Record{Num: 123}))
	require.NoError(t, writer.Close())

	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)
	record, err := reader.Read()
	require.NoError(t, err)
	reader.Close()

	assert.EqualValues(t, 123, record.Num)
}

// The v0.31.3 transactionlog writer produced this fixture with OpenWriter(path, 0),
// one Write per text-format Record below, and Close. Keep it frozen across releases.
func Test_ReadHistoryFromV0313(t *testing.T) {
	reader, err := transactionlog.OpenReader(
		filepath.Join("testdata", "history-v0.31.3.wandb"), observabilitytest.NewTestLogger(t))
	require.NoError(t, err)
	t.Cleanup(reader.Close)

	for _, text := range []string{
		`num: 1 history: {
			step: {num: 2}
			item: {nested_key: "samples" integer: 9007199254740993 value_json: "9007199254740993"}
		}`,
		`num: 2 history: {
			step: {num: 5}
			item: {nested_key: "complete" boolean: false value_json: "false"}
		}`,
	} {
		var want spb.Record
		require.NoError(t, prototext.Unmarshal([]byte(text), &want))

		got, err := reader.Read()
		require.NoError(t, err)
		assert.True(t, proto.Equal(&want, got), "want %v, got %v", &want, got)
	}

	_, err = reader.Read()
	assert.ErrorIs(t, err, io.EOF)
}

func Test_OpenWriter_FileExists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")
	require.NoError(t, os.WriteFile(path, []byte{}, 0o666))

	writer, err := transactionlog.OpenWriter(path, 0)

	assert.Nil(t, writer)
	assert.ErrorIs(t, err, os.ErrExist)
}

func Test_Write_AlreadyClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")
	writer, err := transactionlog.OpenWriter(path, 0)
	require.NoError(t, err)

	require.NoError(t, writer.Close())
	err = writer.Write(&spb.Record{})

	assert.ErrorContains(t, err, "writer is closed")
}

func Test_OpenReader_NoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")

	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))

	assert.Nil(t, reader)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func Test_Read_AlreadyClosed(t *testing.T) {
	path := emptyWandbFile(t)
	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)

	reader.Close()
	record, err := reader.Read()

	assert.Nil(t, record)
	assert.ErrorContains(t, err, "reader is closed")
}

func Test_Read_EOF(t *testing.T) {
	path := emptyWandbFile(t)
	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)

	record, err := reader.Read()

	assert.Nil(t, record)
	assert.ErrorIs(t, err, io.EOF)
}

func Test_Read_SkipsCorruptData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")

	writer, err := transactionlog.OpenWriter(path, 0)
	require.NoError(t, err)

	// The first 7 bytes of the first block are the W&B header.
	//
	// A record with just Num set to a small number is encoded as 2 bytes.
	// An empty record is encoded as 0 bytes.
	// An additional 7 bytes per record are used for the leveldb header.
	// The block size is 32KiB.
	//
	// So after one 9-byte record and 4678 7-byte records, the next record
	// goes into the second block.
	//
	// This is stable because the leveldb and protobuf formats are stable.
	require.NoError(t, writer.Write(&spb.Record{Num: 13})) // bytes 7..15
	for range 4678 {                                       // bytes 16..32761
		require.NoError(t, writer.Write(&spb.Record{}))
	}
	require.NoError(t, writer.Write(&spb.Record{Num: 31})) // 9 bytes
	require.NoError(t, writer.Close())

	// Now corrupt the second record in the file (starting at byte 16).
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteAt([]byte{1, 2, 3, 4, 5, 6, 7}, 16)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)
	defer reader.Close()

	record1, err1 := reader.Read()
	_, err2 := reader.Read() // Second record is corrupt, block is skipped.
	record3, err3 := reader.Read()

	assert.NoError(t, err1)
	assert.ErrorContains(t, err2, "error getting next record")
	assert.NoError(t, err3)
	assert.EqualValues(t, 13, record1.GetNum())
	assert.EqualValues(t, 31, record3.GetNum())
}

func Test_Read_MissingLastChunk(t *testing.T) {
	const blockSize = 32 * 1024
	output := func(num int64, uuid, line string) *spb.Record {
		return &spb.Record{
			Num:        num,
			Uuid:       uuid,
			RecordType: &spb.Record_Output{Output: &spb.OutputRecord{Line: line}},
		}
	}

	for name, size := range map[string]int{"FULL": 4, "FIRST": blockSize} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "run.wandb")
			writer, err := transactionlog.OpenWriter(path, 0)
			require.NoError(t, err)

			// Leave 20 bytes for the next chunk header (7), Num (2), and UUID (11).
			// The second block then holds just record 2's output.
			require.NoError(t, writer.Write(output(1, "", strings.Repeat("a", 32724))))
			require.NoError(t, writer.Write(output(2, "abcd1234", strings.Repeat("b", 32753))))
			line := strings.Repeat("c", size)
			require.NoError(t, writer.Write(output(3, "", line)))
			require.NoError(t, writer.Close())

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			// Drop block 2. Every remaining chunk still passes its own checksum.
			data = append(data[:blockSize], data[2*blockSize:]...)
			reader, err := transactionlog.NewReader(io.NopCloser(bytes.NewReader(data)),
				observabilitytest.NewTestLogger(t))
			require.NoError(t, err)
			defer reader.Close()

			_, err = reader.Read()
			require.NoError(t, err)
			_, err = reader.Read()
			require.ErrorContains(t, err, "missing continuation")
			require.EqualValues(t, blockSize, reader.NextRecordOffset())

			got, err := reader.Read()
			require.NoError(t, err)
			assert.EqualValues(t, 3, got.Num)
			assert.Empty(t, got.Uuid)
			assert.Equal(t, line, got.GetOutput().GetLine())
			_, err = reader.Read()
			assert.ErrorIs(t, err, io.EOF)
		})
	}
}

func Test_ResetLastRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")

	writer, err := transactionlog.OpenWriter(path, 0)
	require.NoError(t, err)
	require.NoError(t, writer.Write(&spb.Record{Num: 13}))
	require.NoError(t, writer.Write(&spb.Record{Num: 14}))
	require.NoError(t, writer.Write(&spb.Record{Num: 15}))
	require.NoError(t, writer.Close())

	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)
	defer reader.Close()

	// Test reading, resetting, and reading again after each record.
	for _, num := range []int{13, 14, 15} {
		record, err := reader.Read()
		require.NoError(t, err)
		assert.EqualValues(t, num, record.GetNum())

		require.NoError(t, reader.ResetLastRead())

		record, err = reader.Read()
		require.NoError(t, err)
		assert.EqualValues(t, num, record.GetNum())
	}
}

func Test_NextRecordOffset_SeekRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")

	writer, err := transactionlog.OpenWriter(path, 0)
	require.NoError(t, err)
	require.NoError(t, writer.Write(&spb.Record{Num: 13}))
	require.NoError(t, writer.Write(&spb.Record{Num: 14}))
	require.NoError(t, writer.Write(&spb.Record{Num: 15}))
	require.NoError(t, writer.Close())

	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)
	defer reader.Close()

	// Capture each record's offset before reading it.
	offsets := make([]int64, 3)
	for i := range offsets {
		offsets[i] = reader.NextRecordOffset()
		_, err := reader.Read()
		require.NoError(t, err)
	}

	// Seeking to a captured offset re-reads the same record.
	for _, i := range []int{2, 0, 1} {
		require.NoError(t, reader.SeekRecord(offsets[i]))
		record, err := reader.Read()
		require.NoError(t, err)
		assert.EqualValues(t, 13+i, record.GetNum())
	}
}

func Test_EOF(t *testing.T) {
	// Test that EOF and ErrUnexpectedEOF errors are correctly wrapped.

	path := filepath.Join(t.TempDir(), "run.wandb")
	writer, err := transactionlog.OpenWriter(path, 0)
	require.NoError(t, err)
	require.NoError(t, writer.Write(&spb.Record{
		RecordType: &spb.Record_History{
			History: &spb.HistoryRecord{
				Item: []*spb.HistoryItem{
					// Results in a 32 KiB record that requires 2 blocks
					// to store, so that we can test errors from the reader
					// returned by Next().
					{Key: "data", ValueJson: strings.Repeat("a", 32*1024)},
				},
			},
		},
	}))
	require.NoError(t, writer.Close())

	data, err := os.ReadFile(path)
	require.NoError(t, err)

	dataEmpty := io.NewSectionReader(bytes.NewReader(data), 0, 0)
	dataShortHeader := io.NewSectionReader(bytes.NewReader(data), 0, 5)
	dataShortFirstChunk := io.NewSectionReader(bytes.NewReader(data), 0, 20)
	dataNoLastChunk := io.NewSectionReader(bytes.NewReader(data), 0, 32*1024)

	doTest := func(t *testing.T, data io.Reader, expectedErr error) {
		logger := observabilitytest.NewTestLogger(t)
		reader, err := transactionlog.NewReader(io.NopCloser(data), logger)
		require.NoError(t, err)
		defer reader.Close()

		_, err = reader.Read()
		assert.ErrorIs(t, err, expectedErr)
	}

	t.Run("empty is EOF", func(t *testing.T) {
		doTest(t, dataEmpty, io.EOF)
	})

	t.Run("short header is ErrUnexpectedEOF", func(t *testing.T) {
		doTest(t, dataShortHeader, io.ErrUnexpectedEOF)
	})

	t.Run("short first chunk is ErrUnexpectedEOF", func(t *testing.T) {
		doTest(t, dataShortFirstChunk, io.ErrUnexpectedEOF)
	})

	t.Run("missing last chunk is ErrUnexpectedEOF", func(t *testing.T) {
		doTest(t, dataNoLastChunk, io.ErrUnexpectedEOF)
	})
}

func Test_Read_VerifiesHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")
	require.NoError(t, os.WriteFile(path, []byte("invalid header"), 0o644))

	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)
	_, err = reader.Read()
	reader.Close()

	assert.ErrorContains(t, err, "invalid W&B identifier")
}

func Test_Read_UnsupportedNewVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")
	// The file version is the 0x02 byte at the end.
	require.NoError(t, os.WriteFile(path, []byte(":W&B\xE1\xBE\x02"), 0o644))

	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)
	_, err = reader.Read()
	reader.Close()

	assertUnsupportedVersion(t, err)
}

func Test_OpenWriter_UnsupportedVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")

	w, err := transactionlog.OpenWriter(path, 2)

	assert.Nil(t, w)
	assertUnsupportedVersion(t, err)
	assert.NoFileExists(t, path)
}

func Test_OpenWriter_WritesVersion(t *testing.T) {

	for _, version := range []uint8{0, 1} {
		t.Run(string(version), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), fmt.Sprintf("run.wandb.%d", version))
			w, err := transactionlog.OpenWriter(path, version)
			require.NoError(t, err)
			require.NoError(t, w.Close())

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, append([]byte(":W&B\xE1\xBE"), version), data)
		})
	}
}

func Test_ReadAfterSeek_VerifiesHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.wandb")

	// Write an invalid 32KiB block followed by a valid empty chunk.
	// A seek must not bypass the invalid header.
	data := make([]byte, 32*1024+7)
	for i := range 32 * 1024 {
		data[i] = byte(i % 256)
	}
	data[32*1024+0] = 0x1b // checksum for zero-length chunk
	data[32*1024+1] = 0xdf
	data[32*1024+2] = 0x05
	data[32*1024+3] = 0xa5
	data[32*1024+4] = 0 // chunk length 0
	data[32*1024+5] = 0
	data[32*1024+6] = 1 // full chunk
	require.NoError(t, os.WriteFile(path, data, 0o644))

	reader, err := transactionlog.OpenReader(path, observabilitytest.NewTestLogger(t))
	require.NoError(t, err)
	defer reader.Close()
	require.NoError(t, reader.SeekRecord(32*1024))
	record, err := reader.Read()

	assert.ErrorContains(t, err, "invalid W&B identifier")
	assert.Nil(t, record)
	assert.EqualValues(t, 32*1024, reader.NextRecordOffset())
}
