package runfiles_test

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filestreamtest"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/filetransfertest"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/paths"
	"github.com/wandb/wandb/core/internal/runconsolelogs"
	. "github.com/wandb/wandb/core/internal/runfiles"
	"github.com/wandb/wandb/core/internal/runfilestest"
	"github.com/wandb/wandb/core/internal/runworktest"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/watchertest"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func stubCreateRunFilesOneFile(
	mockGQLClient *gqlmock.MockClient,
	path string,
) {
	mockGQLClient.StubMatchOnce(
		gqlmock.WithOpName("CreateRunFiles"),
		fmt.Sprintf(`{
			"createRunFiles": {
				"runID": "test-run",
				"files": [
					{
						"name": "%v",
						"uploadUrl": "https://example.com/test-file"
					}
				]
			}
		}`, path),
	)
}

func writeEmptyFile(t *testing.T, path string) {
	require.NoError(t,
		os.MkdirAll(
			filepath.Dir(path),
			syscall.S_IRUSR|syscall.S_IWUSR|syscall.S_IXUSR,
		),
	)

	require.NoError(t,
		os.WriteFile(path, []byte(""), os.FileMode(0)),
	)
}

func rel(t *testing.T, path string) paths.RelativePath {
	relPath, err := paths.Relative(path)
	require.NoError(t, err)
	return *relPath
}

func TestUploader(t *testing.T) {
	var fakeFileStream *filestreamtest.FakeFileStream
	var fakeFileTransfer *filetransfertest.FakeFileTransferManager
	var mockGQLClient *gqlmock.MockClient
	var fakeFileWatcher *watchertest.FakeWatcher
	var uploader Uploader

	// Optional batch delay to use in the uploader.
	var batchDelay time.Duration

	// The sync_dir to set on Settings.
	var syncDir string

	// The files_dir derived from sync_dir (not configurable).
	var filesDir string

	// The ignore_globs to set on Settings.
	var ignoreGlobs []string

	// The _offline mode to set on Settings.
	var isOffline bool

	// Resets test objects and runs a given test.
	runTest := func(
		name string,
		configure func(),
		test func(t *testing.T),
	) {
		// Set a default and allow tests to override it.
		batchDelay = 0
		syncDir = t.TempDir()
		ignoreGlobs = []string{}
		isOffline = false
		configure()

		fakeFileStream = filestreamtest.NewFakeFileStream()

		fakeFileTransfer = filetransfertest.NewFakeFileTransferManager()
		fakeFileTransfer.ShouldCompleteImmediately = true

		mockGQLClient = gqlmock.NewMockClient()

		fakeFileWatcher = watchertest.NewFakeWatcher()

		settings := settings.From(&spb.Settings{
			SyncDir:     &wrapperspb.StringValue{Value: syncDir},
			IgnoreGlobs: &spb.ListStringValue{Value: ignoreGlobs},
			XOffline:    &wrapperspb.BoolValue{Value: isOffline},
		})
		filesDir = settings.GetFilesDir()

		uploader = runfilestest.WithTestDefaults(t,
			runfilestest.Params{
				GraphQL:      mockGQLClient,
				FileStream:   fakeFileStream,
				FileTransfer: fakeFileTransfer,
				FileWatcher:  fakeFileWatcher,
				Settings:     settings,
				BatchDelay:   batchDelay,
			},
		)

		t.Run(name, test)
	}

	policiesUploadImmediately := []spb.FilesItem_PolicyType{
		spb.FilesItem_NOW,
		spb.FilesItem_LIVE,
	}
	for _, policy := range policiesUploadImmediately {
		runTest(fmt.Sprintf("Process with '%v' policy uploads immediately", policy),
			func() {},
			func(t *testing.T) {
				stubCreateRunFilesOneFile(mockGQLClient, "test.txt")
				writeEmptyFile(t, filepath.Join(filesDir, "test.txt"))

				uploader.Process(&spb.FilesRecord{
					Files: []*spb.FilesItem{
						{Path: "test.txt", Policy: policy},
					},
				})
				uploader.Finish()

				assert.Len(t, fakeFileTransfer.Tasks(), 1)
			})
	}

	runTest("Process with 'live' policy watches file",
		func() {},
		func(t *testing.T) {
			writeEmptyFile(t, filepath.Join(filesDir, "test.txt"))

			uploader.Process(&spb.FilesRecord{
				Files: []*spb.FilesItem{
					{Path: "test.txt", Policy: spb.FilesItem_LIVE},
				},
			})
			uploader.Finish()

			assert.True(t,
				fakeFileWatcher.IsWatching(filepath.Join(filesDir, "test.txt")))
		})

	runTest("Process sets file category",
		func() {},
		func(t *testing.T) {
			stubCreateRunFilesOneFile(mockGQLClient, "test.txt")
			writeEmptyFile(t, filepath.Join(filesDir, "test.txt"))

			uploader.Process(&spb.FilesRecord{
				Files: []*spb.FilesItem{
					{
						Path:   "test.txt",
						Policy: spb.FilesItem_NOW,
						Type:   spb.FilesItem_ARTIFACT,
					},
				},
			})
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 1)
			task, ok := fakeFileTransfer.Tasks()[0].(*filetransfer.DefaultUploadTask)
			assert.Equal(t, ok, true)
			assert.Equal(t,
				filetransfer.RunFileKindArtifact,
				task.FileKind,
			)
		})

	runTest("UploadNow uploads given file",
		func() {},
		func(t *testing.T) {
			stubCreateRunFilesOneFile(mockGQLClient, "subdir/test.txt")
			writeEmptyFile(t, filepath.Join(filesDir, "subdir", "test.txt"))

			uploader.UploadNow(
				rel(t, filepath.Join("subdir", "test.txt")),
				filetransfer.RunFileKindOther,
			)
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 1)
		})

	runTest("UploadNow ignores non-existent file",
		func() {},
		func(t *testing.T) {
			stubCreateRunFilesOneFile(mockGQLClient, "subdir/test.txt")

			uploader.UploadNow(
				rel(t, filepath.Join("subdir", "test.txt")),
				filetransfer.RunFileKindOther,
			)
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 0)
		})

	runTest("UploadNow ignores file matching ignore glob",
		func() { ignoreGlobs = []string{"subdir/*/file.txt"} },
		func(t *testing.T) {
			stubCreateRunFilesOneFile(mockGQLClient, "subdir/xyz/file.txt")
			writeEmptyFile(t, filepath.Join(filesDir, "subdir", "xyz", "file.txt"))

			uploader.UploadNow(
				rel(t, filepath.Join("subdir", "xyz", "file.txt")),
				filetransfer.RunFileKindOther,
			)
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 0)
		})

	runTest("UploadNow does nothing if offline",
		func() { isOffline = true },
		func(t *testing.T) {
			stubCreateRunFilesOneFile(mockGQLClient, "subdir/test.txt")
			writeEmptyFile(t, filepath.Join(filesDir, "subdir", "test.txt"))

			uploader.UploadNow(
				rel(t, filepath.Join("subdir", "test.txt")),
				filetransfer.RunFileKindOther,
			)
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 0)
		})

	runTest("upload signals filestream on success",
		func() {},
		func(t *testing.T) {
			stubCreateRunFilesOneFile(mockGQLClient, "subdir/test.txt")
			writeEmptyFile(t, filepath.Join(filesDir, "subdir", "test.txt"))

			uploader.UploadNow(
				rel(t, filepath.Join("subdir", "test.txt")),
				filetransfer.RunFileKindOther,
			)
			uploader.Finish()

			updates := fakeFileStream.GetUpdates()
			require.Len(t, updates, 1)
			uploaded, ok := updates[0].(*filestream.FilesUploadedUpdate)
			require.True(t, ok)
			assert.Equal(t,
				filepath.Join("subdir", "test.txt"),
				uploaded.RelativePath)
		})

	runTest("upload serializes uploads of the same file",
		func() {},
		func(t *testing.T) {
			writeEmptyFile(t, filepath.Join(filesDir, "test.txt"))
			fakeFileTransfer.ShouldCompleteImmediately = false

			// Act 1: trigger two uploads.
			stubCreateRunFilesOneFile(mockGQLClient, "test.txt")
			uploader.UploadNow("test.txt", filetransfer.RunFileKindOther)
			stubCreateRunFilesOneFile(mockGQLClient, "test.txt")
			uploader.UploadNow("test.txt", filetransfer.RunFileKindOther)
			uploader.(UploaderTesting).FlushSchedulingForTest()

			// Assert 1: only one upload task should happen at a time.
			assert.Len(t, fakeFileTransfer.Tasks(), 1)

			// Act 2: complete the first upload task.
			firstUpload := fakeFileTransfer.Tasks()[0]
			firstUpload.Complete(nil)
			uploader.(UploaderTesting).FlushSchedulingForTest()

			// Assert 2: the second upload task should get scheduled.
			assert.Len(t, fakeFileTransfer.Tasks(), 2)
		})

	runTest("upload batches and deduplicates CreateRunFiles calls",
		func() { batchDelay = time.Hour }, // Force batching until Finish() call
		func(t *testing.T) {
			writeEmptyFile(t, filepath.Join(filesDir, "test1.txt"))
			writeEmptyFile(t, filepath.Join(filesDir, "test2.txt"))
			mockGQLClient.StubMatchOnce(
				gomock.All(
					gqlmock.WithOpName("CreateRunFiles"),
					gqlmock.WithVariables(
						gqlmock.GQLVar("files", gomock.Len(2)),
					),
				),
				`{
					"createRunFiles": {
						"runID": "test-run",
						"uploadHeaders": [],
						"files": [
							{
								"name": "test1.txt",
								"uploadURL": ""
							},
							{
								"name": "test2.txt",
								"uploadURL": ""
							}
						]
					}
				}`,
			)

			uploader.UploadNow("test1.txt", filetransfer.RunFileKindOther)
			uploader.UploadNow("test2.txt", filetransfer.RunFileKindOther)
			uploader.UploadNow("test2.txt", filetransfer.RunFileKindOther)
			uploader.Finish()

			assert.True(t, mockGQLClient.AllStubsUsed())
		})

	runTest("upload is no-op if GraphQL returns wrong number of files",
		func() {},
		func(t *testing.T) {
			stubCreateRunFilesOneFile(mockGQLClient, "file1.txt")
			writeEmptyFile(t, filepath.Join(filesDir, "file1.txt"))
			writeEmptyFile(t, filepath.Join(filesDir, "file2.txt"))

			// This tries to upload 2 files, but GraphQL returns 1 file.
			uploader.UploadAtEnd("file1.txt", filetransfer.RunFileKindOther)
			uploader.UploadAtEnd("file2.txt", filetransfer.RunFileKindOther)
			uploader.UploadRemaining()
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 0)
		})

	runTest("UploadRemaining uploads all files using GraphQL response",
		func() {},
		func(t *testing.T) {
			mockGQLClient.StubMatchOnce(
				gqlmock.WithOpName("CreateRunFiles"),
				`{
					"createRunFiles": {
						"runID": "test-run",
						"uploadHeaders": ["Header1:Value1", "Header2:Value2"],
						"files": [
							{
								"name": "test-file1",
								"uploadUrl": "URL1"
							},
							{
								"name": "subdir/test-file2",
								"uploadUrl": "URL2"
							}
						]
					}
				}`,
			)
			writeEmptyFile(t, filepath.Join(filesDir, "test-file1"))
			writeEmptyFile(t, filepath.Join(filesDir, "subdir", "test-file2"))

			uploader.UploadAtEnd("test-file1", filetransfer.RunFileKindOther)
			uploader.UploadAtEnd(
				rel(t, filepath.Join("subdir", "test-file2")),
				filetransfer.RunFileKindOther,
			)
			uploader.UploadRemaining()
			uploader.Finish()

			uploadTasks := fakeFileTransfer.Tasks()
			require.Len(t, uploadTasks, 2)

			task, ok := uploadTasks[0].(*filetransfer.DefaultUploadTask)
			assert.Equal(t, ok, true)
			assert.Equal(t,
				filepath.Join(filesDir, "test-file1"),
				task.Path)
			assert.Equal(t, "test-file1", task.Name)
			assert.Equal(t, "URL1", task.Url)
			assert.Equal(t,
				http.Header{"Header1": {"Value1"}, "Header2": {"Value2"}},
				task.Headers)

			task, ok = uploadTasks[1].(*filetransfer.DefaultUploadTask)
			assert.Equal(t, ok, true)
			assert.Equal(t,
				filepath.Join(filesDir, "subdir", "test-file2"),
				task.Path)
			assert.Equal(t, "subdir/test-file2", task.Name)
			assert.Equal(t, "URL2", task.Url)
			assert.Equal(t,
				http.Header{"Header1": {"Value1"}, "Header2": {"Value2"}},
				task.Headers)
		})

	runTest("Process same file twice (unchanged) does not schedule reupload",
		func() { /* no batchDelay => immediate batching */ },
		func(t *testing.T) {
			fakeFileTransfer.ShouldCompleteImmediately = false

			testRel := "test_no_reupload.txt"
			testAbs := filepath.Join(filesDir, testRel)
			writeEmptyFile(t, testAbs)

			require.NoError(t, os.Chmod(testAbs, os.FileMode(0o644)))

			// 1) First Process -> schedules a single upload task.
			stubCreateRunFilesOneFile(mockGQLClient, testRel)
			uploader.Process(&spb.FilesRecord{
				Files: []*spb.FilesItem{
					{Path: testRel, Policy: spb.FilesItem_NOW},
				},
			})
			// Wait until CreateRunFiles scheduling is done.
			uploader.(UploaderTesting).FlushSchedulingForTest()
			require.Len(t,
				fakeFileTransfer.Tasks(),
				1,
				"first upload should schedule exactly one task",
			)

			// Complete the first upload so savedFile records the last uploaded state.
			fakeFileTransfer.Tasks()[0].Complete(nil)
			uploader.(UploaderTesting).FlushSchedulingForTest()

			// 2) Second Process with the SAME, UNCHANGED file -> should NOT schedule another task.
			stubCreateRunFilesOneFile(mockGQLClient, testRel)
			uploader.Process(&spb.FilesRecord{
				Files: []*spb.FilesItem{
					{Path: testRel, Policy: spb.FilesItem_NOW},
				},
			})
			uploader.(UploaderTesting).FlushSchedulingForTest()

			assert.Len(t, fakeFileTransfer.Tasks(), 1,
				"unchanged file must not schedule a second upload task")

			// Clean up.
			uploader.Finish()
		},
	)

	runTest("Process reuploads when file modified between calls",
		func() { /* no batchDelay => immediate batching */ },
		func(t *testing.T) {
			fakeFileTransfer.ShouldCompleteImmediately = false

			testRel := "test_reupload_on_change.txt"
			testAbs := filepath.Join(filesDir, testRel)
			writeEmptyFile(t, testAbs)

			require.NoError(t, os.Chmod(testAbs, os.FileMode(0o644)))

			// 1) First Process -> schedules a single upload task.
			stubCreateRunFilesOneFile(mockGQLClient, testRel)
			uploader.Process(&spb.FilesRecord{
				Files: []*spb.FilesItem{
					{Path: testRel, Policy: spb.FilesItem_NOW},
				},
			})
			uploader.(UploaderTesting).FlushSchedulingForTest()
			require.Len(t,
				fakeFileTransfer.Tasks(),
				1,
				"first upload should schedule exactly one task",
			)

			// Complete the first upload.
			fakeFileTransfer.Tasks()[0].Complete(nil)
			uploader.(UploaderTesting).FlushSchedulingForTest()

			// Modify the file (size changes).
			require.NoError(t, os.Chmod(testAbs, os.FileMode(0o644)))
			require.NoError(t, os.WriteFile(testAbs, []byte("changed"), 0o644))

			// 2) Second Process after modification -> should schedule a new task.
			stubCreateRunFilesOneFile(mockGQLClient, testRel)
			uploader.Process(&spb.FilesRecord{
				Files: []*spb.FilesItem{
					{Path: testRel, Policy: spb.FilesItem_NOW},
				},
			})
			uploader.(UploaderTesting).FlushSchedulingForTest()

			assert.Len(t, fakeFileTransfer.Tasks(), 2,
				"modified file should schedule a new upload task")

			// Complete the second upload and finish to avoid dangling goroutines.
			fakeFileTransfer.Tasks()[1].Complete(nil)
			uploader.(UploaderTesting).FlushSchedulingForTest()
			uploader.Finish()
		},
	)

	runTest("Process reuploads when bytes change but size is the same",
		func() { /* no batchDelay */ },
		func(t *testing.T) {
			fakeFileTransfer.ShouldCompleteImmediately = false

			testRel := "same_size_change.txt"
			testAbs := filepath.Join(filesDir, testRel)
			writeEmptyFile(t, testAbs)
			require.NoError(t, os.Chmod(testAbs, os.FileMode(0o644)))

			// Write 4 bytes, make file writable.
			require.NoError(t, os.WriteFile(testAbs, []byte("AAAA"), 0o644))

			// First upload.
			stubCreateRunFilesOneFile(mockGQLClient, testRel)
			uploader.Process(&spb.FilesRecord{
				Files: []*spb.FilesItem{{Path: testRel, Policy: spb.FilesItem_NOW}},
			})
			uploader.(UploaderTesting).FlushSchedulingForTest()
			require.Len(t, fakeFileTransfer.Tasks(), 1)
			fakeFileTransfer.Tasks()[0].Complete(nil)
			uploader.(UploaderTesting).FlushSchedulingForTest()

			// Overwrite with same size but different bytes.
			require.NoError(t, os.WriteFile(testAbs, []byte("BBBB"), 0o644))

			// Second Process should schedule reupload (hash differs).
			stubCreateRunFilesOneFile(mockGQLClient, testRel)
			uploader.Process(&spb.FilesRecord{
				Files: []*spb.FilesItem{{Path: testRel, Policy: spb.FilesItem_NOW}},
			})
			uploader.(UploaderTesting).FlushSchedulingForTest()

			assert.Len(t, fakeFileTransfer.Tasks(), 2,
				"same-size content change must schedule reupload")

			// Finish cleanly.
			fakeFileTransfer.Tasks()[1].Complete(nil)
			uploader.(UploaderTesting).FlushSchedulingForTest()
			uploader.Finish()
		},
	)
}

// deleteMediaTest holds the state for TestDeleteMediaAfterUpload.
//
// Files are sent the way the SDK sends them from run.log and run.save: with
// the given policy and no file type (FilesItem.OTHER).
type deleteMediaTest struct {
	t            *testing.T
	uploader     Uploader
	fileStream   *filestreamtest.FakeFileStream
	fileTransfer *filetransfertest.FakeFileTransferManager
	gqlClient    *gqlmock.MockClient
	filesDir     string
}

type deleteMediaOpts struct {
	deleteMedia bool
	offline     bool
}

func newDeleteMediaTest(t *testing.T, opts deleteMediaOpts) *deleteMediaTest {
	t.Helper()

	testSettings := settings.From(&spb.Settings{
		SyncDir: &wrapperspb.StringValue{Value: t.TempDir()},
		DeleteMediaAfterUpload: &wrapperspb.BoolValue{
			Value: opts.deleteMedia,
		},
		XOffline: &wrapperspb.BoolValue{Value: opts.offline},
	})

	fileTransfer := filetransfertest.NewFakeFileTransferManager()
	fileStream := filestreamtest.NewFakeFileStream()
	gqlClient := gqlmock.NewMockClient()
	extraWork := runworktest.New()
	t.Cleanup(extraWork.Close)

	return &deleteMediaTest{
		t:            t,
		fileStream:   fileStream,
		fileTransfer: fileTransfer,
		gqlClient:    gqlClient,
		filesDir:     testSettings.GetFilesDir(),
		uploader: runfilestest.WithTestDefaults(t, runfilestest.Params{
			GraphQL:      gqlClient,
			ExtraWork:    extraWork,
			FileStream:   fileStream,
			FileTransfer: fileTransfer,
			FileWatcher:  watchertest.NewFakeWatcher(),
			Settings:     testSettings,
		}),
	}
}

// writeFile writes a file under the files directory and returns its path.
func (d *deleteMediaTest) writeFile(runPath, content string) string {
	d.t.Helper()
	path := filepath.Join(d.filesDir, runPath)
	require.NoError(d.t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(d.t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

// process sends the file to the uploader with the given policy, as the SDK
// does.
func (d *deleteMediaTest) process(
	runPath string,
	policy spb.FilesItem_PolicyType,
) {
	d.t.Helper()
	d.processTyped(runPath, policy, spb.FilesItem_OTHER)
}

// processTyped sends the file to the uploader with a policy and a file type.
func (d *deleteMediaTest) processTyped(
	runPath string,
	policy spb.FilesItem_PolicyType,
	fileType spb.FilesItem_FileType,
) {
	d.t.Helper()
	stubCreateRunFilesOneFile(d.gqlClient, runPath)
	d.uploader.Process(&spb.FilesRecord{
		Files: []*spb.FilesItem{{
			Path:   runPath,
			Policy: policy,
			Type:   fileType,
		}},
	})
	d.uploader.(UploaderTesting).FlushSchedulingForTest()
}

// completeTask completes the upload task at the index, failing it if given
// an error.
func (d *deleteMediaTest) completeTask(index int, err error) {
	d.t.Helper()
	tasks := d.fileTransfer.Tasks()
	require.Greater(d.t, len(tasks), index)
	task, ok := tasks[index].(*filetransfer.DefaultUploadTask)
	require.True(d.t, ok)
	if err != nil {
		task.SetError(err)
	}
	task.Complete(nil)
}

func TestDeleteMediaAfterUpload(t *testing.T) {
	const mediaPath = "media/videos/video_1_abc.mp4"

	t.Run("deleted after successful upload", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.NoFileExists(t, path)
	})

	t.Run("removes a file symlink but keeps its target", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		target := filepath.Join(t.TempDir(), "video.mp4")
		require.NoError(t, os.WriteFile(target, []byte("video"), 0o644))
		require.NoError(t, os.MkdirAll(d.filesDir, 0o755))
		link := filepath.Join(d.filesDir, "video.mp4")
		require.NoError(t, os.Symlink(target, link))

		d.process("video.mp4", spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.Len(t, d.fileTransfer.Tasks(), 1)
		_, err := os.Lstat(link)
		assert.ErrorIs(t, err, os.ErrNotExist)
		assert.FileExists(t, target)
	})

	t.Run("keeps files reached through a symlinked directory outside the run", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		targetDir := t.TempDir()
		target := filepath.Join(targetDir, "video.mp4")
		require.NoError(t, os.WriteFile(target, []byte("video"), 0o644))
		require.NoError(t, os.MkdirAll(d.filesDir, 0o755))
		require.NoError(t, os.Symlink(targetDir, filepath.Join(d.filesDir, "external")))

		d.process("external/video.mp4", spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.FileExists(t, target)
		assert.FileExists(t, filepath.Join(d.filesDir, "external", "video.mp4"))
	})

	t.Run("keeps writing the active console file after a client publishes it", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
			d.fileTransfer.ShouldCompleteImmediately = true
			defer d.uploader.Finish()
			writer := runconsolelogs.NewOutputFileWriter(runconsolelogs.OutputFileWriterParams{
				FilesDir:       d.filesDir,
				OutputFileName: "output.log",
				Logger:         observabilitytest.NewTestLogger(t),
				UploaderOrNil:  d.uploader,
			})
			defer writer.Finish()

			writer.UpdateLine(0, runconsolelogs.RunLogsLineForTest("first"))
			synctest.Wait()
			d.process("output.log", spb.FilesItem_NOW)
			stubCreateRunFilesOneFile(d.gqlClient, "output.log") // Writer finish.
			require.Len(t, d.fileTransfer.Tasks(), 1)
			writer.UpdateLine(1, runconsolelogs.RunLogsLineForTest("second"))
			time.Sleep(5 * time.Second)
			synctest.Wait()

			content, err := os.ReadFile(filepath.Join(d.filesDir, "output.log"))
			require.NoError(t, err)
			assert.Equal(t, "first\nsecond\n", string(content))
		})
	})

	t.Run("kept until the upload completes", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		require.Len(t, d.fileTransfer.Tasks(), 1)
		assert.FileExists(t, path)

		d.completeTask(0, nil)
		d.uploader.Finish()

		assert.NoFileExists(t, path)
	})

	t.Run("kept when upload fails", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.completeTask(0, errors.New("upload failed"))
		d.uploader.Finish()

		assert.FileExists(t, path)
	})

	t.Run("kept when setting is off", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: false})
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.FileExists(t, path)
	})

	t.Run("kept when offline", func(t *testing.T) {
		d := newDeleteMediaTest(t,
			deleteMediaOpts{deleteMedia: true, offline: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.Empty(t, d.fileTransfer.Tasks())
		assert.FileExists(t, path)
	})

	// The decision does not depend on the file's name or directory.
	for _, runPath := range []string{
		"media_stats.csv",
		"media-notes.txt",
		"output.txt",
		"results/table.csv",
		"media/images/img_0_abc.png",
	} {
		t.Run("deleted for a 'now' file from the SDK: "+runPath, func(t *testing.T) {
			d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
			d.fileTransfer.ShouldCompleteImmediately = true
			path := d.writeFile(runPath, "content")

			d.process(runPath, spb.FilesItem_NOW)
			d.uploader.Finish()

			assert.Len(t, d.fileTransfer.Tasks(), 1)
			assert.NoFileExists(t, path)
		})
	}

	// Files that wandb writes itself reach the uploader with a file type.
	for _, fileType := range []spb.FilesItem_FileType{
		spb.FilesItem_WANDB,
		spb.FilesItem_ARTIFACT,
		spb.FilesItem_MEDIA,
	} {
		t.Run(fmt.Sprintf("kept for a 'now' file of type '%v'", fileType), func(t *testing.T) {
			d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
			d.fileTransfer.ShouldCompleteImmediately = true
			path := d.writeFile("requirements.txt", "wandb")

			d.processTyped("requirements.txt", spb.FilesItem_NOW, fileType)
			d.uploader.Finish()

			assert.Len(t, d.fileTransfer.Tasks(), 1)
			assert.FileExists(t, path)
		})
	}

	t.Run("kept when a wandb file is also sent by the SDK as 'now'", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile("requirements.txt", "wandb")

		d.processTyped("requirements.txt", spb.FilesItem_NOW, spb.FilesItem_WANDB)
		d.process("requirements.txt", spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.FileExists(t, path)
	})

	t.Run("kept for files uploaded with UploadNow", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile("output.log", "line")
		stubCreateRunFilesOneFile(d.gqlClient, "output.log")

		d.uploader.UploadNow(rel(t, "output.log"), filetransfer.RunFileKindWandb)
		d.uploader.(UploaderTesting).FlushSchedulingForTest()
		d.uploader.Finish()

		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.FileExists(t, path)
	})

	t.Run("kept when a file from UploadNow is also sent by the SDK as 'now'", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile("output.log", "line")
		stubCreateRunFilesOneFile(d.gqlClient, "output.log")

		d.uploader.UploadNow(rel(t, "output.log"), filetransfer.RunFileKindWandb)
		d.process("output.log", spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.FileExists(t, path)
	})

	for _, policy := range []spb.FilesItem_PolicyType{
		spb.FilesItem_LIVE,
		spb.FilesItem_END,
	} {
		t.Run(fmt.Sprintf("kept for '%v' files", policy), func(t *testing.T) {
			d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
			d.fileTransfer.ShouldCompleteImmediately = true
			path := d.writeFile(mediaPath, "video")

			d.process(mediaPath, policy)
			d.uploader.UploadRemaining()
			d.uploader.(UploaderTesting).FlushSchedulingForTest()
			d.uploader.Finish()

			assert.NotEmpty(t, d.fileTransfer.Tasks())
			assert.FileExists(t, path)
		})
	}

	t.Run("kept when 'live' policy arrives during the upload", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.process(mediaPath, spb.FilesItem_LIVE)
		d.fileTransfer.CompleteTasks()
		d.uploader.UploadRemaining()
		d.uploader.(UploaderTesting).FlushSchedulingForTest()
		d.fileTransfer.CompleteTasks()
		d.uploader.Finish()

		assert.FileExists(t, path)
	})

	t.Run("kept when 'end' policy arrives during the upload", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.process(mediaPath, spb.FilesItem_END)
		d.fileTransfer.CompleteTasks()
		d.fileTransfer.CompleteTasks()
		d.uploader.Finish()

		assert.FileExists(t, path)
	})

	for _, policy := range []spb.FilesItem_PolicyType{
		spb.FilesItem_LIVE,
		spb.FilesItem_END,
	} {
		t.Run(fmt.Sprintf("kept when 'now' arrives after '%v'", policy), func(t *testing.T) {
			d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
			d.fileTransfer.ShouldCompleteImmediately = true
			path := d.writeFile(mediaPath, "video")

			d.process(mediaPath, policy)
			d.process(mediaPath, spb.FilesItem_NOW)
			d.uploader.UploadRemaining()
			d.uploader.(UploaderTesting).FlushSchedulingForTest()
			d.uploader.Finish()

			assert.NotEmpty(t, d.fileTransfer.Tasks())
			assert.FileExists(t, path)
		})
	}

	t.Run("kept when 'now' arrives after UploadAtEnd", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.uploader.UploadAtEnd(rel(t, mediaPath), filetransfer.RunFileKindMedia)
		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.FileExists(t, path)
	})

	t.Run("kept when UploadAtEnd is requested during the upload", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.UploadAtEnd(rel(t, mediaPath), filetransfer.RunFileKindMedia)
		d.fileTransfer.CompleteTasks()
		d.fileTransfer.CompleteTasks()
		d.uploader.Finish()

		assert.FileExists(t, path)
	})

	t.Run("kept while a reupload is queued", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "version 1")

		d.process(mediaPath, spb.FilesItem_NOW)
		require.Len(t, d.fileTransfer.Tasks(), 1)

		// The file is rewritten and re-sent while the first upload is
		// in flight, which queues a reupload.
		require.NoError(t, os.WriteFile(path, []byte("version 2"), 0o644))
		d.process(mediaPath, spb.FilesItem_NOW)
		require.Len(t, d.fileTransfer.Tasks(), 1)

		// Finishing the first upload starts the reupload.
		d.completeTask(0, nil)
		require.Len(t, d.fileTransfer.Tasks(), 2)
		assert.FileExists(t, path)

		// Once the reupload completes, the file is deleted.
		d.completeTask(1, nil)
		d.uploader.Finish()
		assert.NoFileExists(t, path)
	})

	t.Run("queued reupload of same content does not upload a deleted file", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.process(mediaPath, spb.FilesItem_NOW) // queues a reupload
		require.Len(t, d.fileTransfer.Tasks(), 1)

		d.completeTask(0, nil)
		d.uploader.Finish()

		// The queued reupload finds the content unchanged and is skipped.
		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.NoFileExists(t, path)
	})

	t.Run("kept when changed during the upload", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "version 1")

		d.process(mediaPath, spb.FilesItem_NOW)
		require.NoError(t, os.WriteFile(path, []byte("version 2"), 0o644))
		d.completeTask(0, nil)
		d.uploader.Finish()

		assert.FileExists(t, path)
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "version 2", string(content))
	})

	t.Run("kept until the backend acknowledges the upload", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()

		// The upload succeeded, but the backend wasn't told yet.
		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.FileExists(t, path)

		d.fileStream.CompleteUploadedAcks(nil)

		assert.NoFileExists(t, path)
	})

	t.Run("kept when the filestream request fails", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()
		d.fileStream.CompleteUploadedAcks(
			errors.New("filestream: failed to send: network down"))

		assert.FileExists(t, path)
	})

	t.Run("kept when same content is logged again after a failed request", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.fileStream.CompleteUploadedAcks(errors.New("failed"))

		// The content is already on the server, so it isn't uploaded again,
		// but the backend was never told, so the file must stay.
		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.FileExists(t, path)
	})

	t.Run("kept when the acknowledgement arrives after a reupload is queued", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		path := d.writeFile(mediaPath, "version 1")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.completeTask(0, nil)
		require.FileExists(t, path)

		// The file is rewritten and sent again before the first upload
		// is acknowledged, which starts a second upload.
		require.NoError(t, os.WriteFile(path, []byte("version 2"), 0o644))
		d.process(mediaPath, spb.FilesItem_NOW)
		require.Len(t, d.fileTransfer.Tasks(), 2)

		// The first acknowledgement covers other content and arrives while
		// the second upload is in flight.
		d.fileStream.CompleteUploadedAcks(nil)
		assert.FileExists(t, path)

		// The second acknowledgement deletes the file.
		d.completeTask(1, nil)
		d.fileStream.CompleteUploadedAcks(nil)
		assert.NoFileExists(t, path)
	})

	t.Run("kept when the file is rewritten before the acknowledgement", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "version 1")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()
		require.NoError(t, os.WriteFile(path, []byte("version 2"), 0o644))
		d.fileStream.CompleteUploadedAcks(nil)

		assert.FileExists(t, path)
	})

	t.Run("keeps a rewrite matching an older acknowledgement", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "version 1")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.writeFile(mediaPath, "version 2")
		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()
		require.Len(t, d.fileTransfer.Tasks(), 2)
		d.writeFile(mediaPath, "version 1")
		d.fileStream.CompleteUploadedAcks(nil)

		content, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "version 1", string(content))
	})

	t.Run("duplicate content waits for the acknowledgement", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		require.FileExists(t, path)

		// The same content is sent again before the backend acknowledged
		// the first upload. It must not be deleted early.
		d.process(mediaPath, spb.FilesItem_NOW)
		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.FileExists(t, path)

		d.fileStream.CompleteUploadedAcks(nil)
		d.uploader.Finish()

		assert.NoFileExists(t, path)
	})

	t.Run("duplicate content is deleted if already acknowledged", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.fileStream.CompleteUploadedAcks(nil)
		require.NoFileExists(t, path)

		d.writeFile(mediaPath, "video")
		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.Len(t, d.fileTransfer.Tasks(), 1)
		assert.NoFileExists(t, path)
	})

	t.Run("acknowledgement is ignored when setting is off", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: false})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_NOW)
		d.uploader.Finish()
		d.fileStream.CompleteUploadedAcks(nil)

		assert.FileExists(t, path)
	})

	t.Run("acknowledgement is ignored for 'live' files", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileStream.HoldUploadedAcks(true)
		d.fileTransfer.ShouldCompleteImmediately = true
		path := d.writeFile(mediaPath, "video")

		d.process(mediaPath, spb.FilesItem_LIVE)
		d.uploader.Finish()
		d.fileStream.CompleteUploadedAcks(nil)

		assert.FileExists(t, path)
	})
}
