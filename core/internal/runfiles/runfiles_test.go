package runfiles_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hashicorp/go-retryablehttp"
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

func cleanupNow(path string) *spb.FilesRecord {
	return &spb.FilesRecord{Files: []*spb.FilesItem{{
		Path:              path,
		Policy:            spb.FilesItem_NOW,
		DeleteAfterUpload: true,
	}}}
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
	var deleteAfterUpload bool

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
		deleteAfterUpload = false
		configure()

		fakeFileStream = filestreamtest.NewFakeFileStream()

		fakeFileTransfer = filetransfertest.NewFakeFileTransferManager()
		fakeFileTransfer.ShouldCompleteImmediately = true

		mockGQLClient = gqlmock.NewMockClient()

		fakeFileWatcher = watchertest.NewFakeWatcher()

		settings := settings.From(&spb.Settings{
			SyncDir:                &wrapperspb.StringValue{Value: syncDir},
			IgnoreGlobs:            &spb.ListStringValue{Value: ignoreGlobs},
			XOffline:               &wrapperspb.BoolValue{Value: isOffline},
			DeleteMediaAfterUpload: wrapperspb.Bool(deleteAfterUpload),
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

	const name = "media/image.png"
	publishUntilURLRequested := func() chan struct{} {
		requested, release := make(chan struct{}), make(chan struct{})
		mockGQLClient.StubMatchOnce(gomock.Cond(func(any) bool {
			close(requested)
			<-release
			return true
		}), `{"createRunFiles":{"files":[{"name":"media/image.png","uploadUrl":"url"}]}}`)
		uploader.Process(cleanupNow(name))
		<-requested
		return release
	}

	runTest("republishing the same media while a URL is pending uploads it once",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			path := filepath.Join(filesDir, name)
			writeEmptyFile(t, path)
			release := publishUntilURLRequested()
			uploader.Process(cleanupNow(name))
			close(release)
			uploader.Finish()

			assert.Len(t, mockGQLClient.AllRequests(), 1)
			assert.Len(t, fakeFileTransfer.Tasks(), 1)
			assert.NoFileExists(t, path)
		})

	runTest("older transfer keeps the file while a newer URL is pending",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			path := filepath.Join(filesDir, name)
			writeEmptyFile(t, path)
			fakeFileTransfer.ShouldCompleteImmediately = false
			stubCreateRunFilesOneFile(mockGQLClient, name)
			uploader.Process(cleanupNow(name))
			uploader.(UploaderTesting).FlushSchedulingForTest()
			require.Len(t, fakeFileTransfer.Tasks(), 1)

			// Leave the file unchanged so only the pending publication prevents deletion.
			release := publishUntilURLRequested()
			fakeFileTransfer.Tasks()[0].Complete(nil)
			assert.FileExists(t, path)
			close(release)

			uploader.(UploaderTesting).FlushSchedulingForTest()
			require.Len(t, fakeFileTransfer.Tasks(), 2)
			fakeFileTransfer.Tasks()[1].Complete(nil)
			uploader.Finish()
			assert.NoFileExists(t, path)
		})

	runTest("KeepLocal prevents media deletion while an upload URL is pending",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			path := filepath.Join(filesDir, name)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
			require.NoError(t, os.WriteFile(path, []byte("image"), 0o600))

			release := publishUntilURLRequested()
			uploader.KeepLocal(rel(t, name))
			close(release)
			uploader.(UploaderTesting).FlushSchedulingForTest()
			require.Len(t, fakeFileTransfer.Tasks(), 1)
			require.FileExists(t, path)

			// Retained files don't need a second transfer for unchanged content.
			stubCreateRunFilesOneFile(mockGQLClient, name)
			uploader.Process(cleanupNow(name))
			uploader.Finish()
			assert.Len(t, fakeFileTransfer.Tasks(), 1)
			assert.FileExists(t, path)
		})

	runTest("after a batch URL request fails, only the file published again uploads",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			const other = "media/other.png"
			writeEmptyFile(t, filepath.Join(filesDir, name))
			writeEmptyFile(t, filepath.Join(filesDir, other))
			requested, release := make(chan struct{}), make(chan struct{})
			mockGQLClient.StubMatchWithError(gomock.Cond(func(any) bool {
				close(requested)
				<-release
				return true
			}), os.ErrPermission)
			stubCreateRunFilesOneFile(mockGQLClient, name)

			record := cleanupNow(name)
			record.Files = append(record.Files, cleanupNow(other).Files...)
			uploader.Process(record)
			<-requested
			uploader.Process(cleanupNow(name))
			uploader.Process(cleanupNow(name))
			close(release)
			uploader.Finish()

			assert.Len(t, mockGQLClient.AllRequests(), 2)
			assert.Len(t, fakeFileTransfer.Tasks(), 1)
			assert.NoFileExists(t, filepath.Join(filesDir, name))
			assert.FileExists(t, filepath.Join(filesDir, other))
		})

	runTest("a missing file still uploads if recreated and republished before its batch finishes",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			path := filepath.Join(filesDir, name)
			writeEmptyFile(t, filepath.Join(filesDir, "other.txt"))
			record := cleanupNow(name)
			record.Files = append(record.Files, &spb.FilesItem{Path: "other.txt"})
			requested, release := make(chan struct{}), make(chan struct{})
			mockGQLClient.StubMatchOnce(gomock.Cond(func(any) bool {
				close(requested)
				<-release
				return true
			}), `{"createRunFiles":{"files":[{"name":"other.txt","uploadUrl":"url"}]}}`)
			stubCreateRunFilesOneFile(mockGQLClient, name)

			uploader.Process(record)
			<-requested
			writeEmptyFile(t, path)
			uploader.Process(cleanupNow(name))
			close(release)
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 2)
			assert.NoFileExists(t, path)
		})

	runTest("a failed upload keeps the media until the queued retry succeeds",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			path := filepath.Join(filesDir, name)
			writeEmptyFile(t, path)
			fakeFileTransfer.ShouldCompleteImmediately = false
			for range 2 {
				stubCreateRunFilesOneFile(mockGQLClient, name)
				uploader.Process(cleanupNow(name))
				uploader.(UploaderTesting).FlushSchedulingForTest()
			}
			require.Len(t, fakeFileTransfer.Tasks(), 1)
			first := fakeFileTransfer.Tasks()[0].(*filetransfer.DefaultUploadTask)
			first.SetError(os.ErrPermission)
			first.Complete(nil)
			require.FileExists(t, path)
			require.Len(t, fakeFileTransfer.Tasks(), 2)
			fakeFileTransfer.Tasks()[1].Complete(nil)
			uploader.Finish()
			assert.NoFileExists(t, path)
		})

	for _, kind := range []string{"file", "symlink target"} {
		runTest("cleanup preserves an atomically replaced "+kind,
			func() { deleteAfterUpload = true },
			func(t *testing.T) {
				path := filepath.Join(filesDir, name)
				target := path
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				if kind == "symlink target" {
					target = filepath.Join(t.TempDir(), filepath.Base(name))
					require.NoError(t, os.Symlink(target, path))
				}
				require.NoError(t, os.WriteFile(target, []byte("old"), 0o600))
				fakeFileTransfer.ShouldCompleteImmediately = false
				stubCreateRunFilesOneFile(mockGQLClient, name)
				uploader.Process(cleanupNow(name))
				uploader.(UploaderTesting).FlushSchedulingForTest()
				require.Len(t, fakeFileTransfer.Tasks(), 1)

				require.NoError(t, os.WriteFile(target+".tmp", []byte("new"), 0o600))
				require.NoError(t, os.Rename(target+".tmp", target))
				fakeFileTransfer.Tasks()[0].Complete(nil)
				uploader.Finish()

				body, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, "new", string(body))
			})
	}

	runTest("NOW file cleanup keeps media needed by a symlink queued for END upload",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			writeEmptyFile(t, filepath.Join(filesDir, name))
			link := filepath.Join(filesDir, "saved.png")
			require.NoError(t, os.Symlink(filepath.FromSlash(name), link))
			uploader.Process(&spb.FilesRecord{Files: []*spb.FilesItem{{
				Path: "saved.png", Policy: spb.FilesItem_END,
			}}})

			stubCreateRunFilesOneFile(mockGQLClient, name)
			uploader.Process(cleanupNow(name))
			uploader.(UploaderTesting).FlushSchedulingForTest()
			stubCreateRunFilesOneFile(mockGQLClient, "saved.png")
			uploader.UploadRemaining()
			uploader.Finish()

			require.Len(t, fakeFileTransfer.Tasks(), 2)
			task := fakeFileTransfer.Tasks()[1].(*filetransfer.DefaultUploadTask)
			assert.Equal(t, link, task.Path)
			assert.FileExists(t, task.Path)
		})

	runTest("cleanup excludes non-media files and directory symlinks",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			writeEmptyFile(t, filepath.Join(filesDir, "output.log"))
			require.NoError(t, os.Mkdir(filepath.Join(filesDir, "media"), 0o755))
			require.NoError(t, os.Symlink("..", filepath.Join(filesDir, "media", "alias")))
			for _, path := range []string{"output.log", "media/alias/output.log"} {
				stubCreateRunFilesOneFile(mockGQLClient, path)
				uploader.Process(cleanupNow(path))
				uploader.(UploaderTesting).FlushSchedulingForTest()
			}
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 2)
			assert.FileExists(t, filepath.Join(filesDir, "output.log"))
		})

	runTest("KeepLocal protects a differently cased alias",
		func() { deleteAfterUpload = true },
		func(t *testing.T) {
			path := filepath.Join(filesDir, name)
			writeEmptyFile(t, path)
			const alias = "media/IMAGE.PNG"
			_, err := os.Stat(filepath.Join(filesDir, alias))
			if os.IsNotExist(err) {
				t.Skip("case-sensitive filesystem")
			}
			require.NoError(t, err)
			uploader.KeepLocal(rel(t, alias))
			stubCreateRunFilesOneFile(mockGQLClient, name)
			uploader.Process(cleanupNow(name))
			uploader.Finish()

			assert.Len(t, fakeFileTransfer.Tasks(), 1)
			assert.FileExists(t, path)
		})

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

			assert.Equal(t,
				[]filestream.Update{
					&filestream.FilesUploadedUpdate{
						RelativePath: filepath.Join("subdir", "test.txt"),
					},
				},
				fakeFileStream.GetUpdates())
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
	batchDelay  time.Duration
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
			BatchDelay:   opts.batchDelay,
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

func (d *deleteMediaTest) process(runPath string, policy spb.FilesItem_PolicyType) {
	d.t.Helper()
	d.publish(&spb.FilesItem{Path: runPath, Policy: policy, DeleteAfterUpload: true})
}

func (d *deleteMediaTest) publish(file *spb.FilesItem) {
	d.t.Helper()
	stubCreateRunFilesOneFile(d.gqlClient, file.GetPath())
	d.uploader.Process(&spb.FilesRecord{Files: []*spb.FilesItem{file}})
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

	t.Run("removes a leaf symlink without deleting through symlinks", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		d.fileTransfer.ShouldCompleteImmediately = true
		targetDir := t.TempDir()
		target := filepath.Join(targetDir, "video.mp4")
		require.NoError(t, os.WriteFile(target, []byte("video"), 0o644))
		mediaDir := filepath.Join(d.filesDir, "media")
		require.NoError(t, os.MkdirAll(mediaDir, 0o755))
		link := filepath.Join(mediaDir, "video.mp4")
		require.NoError(t, os.Symlink(target, link))
		require.NoError(t, os.Symlink(targetDir, filepath.Join(mediaDir, "external")))

		d.process("media/video.mp4", spb.FilesItem_NOW)
		d.process("media/external/video.mp4", spb.FilesItem_NOW)
		d.uploader.Finish()

		assert.Len(t, d.fileTransfer.Tasks(), 2)
		_, err := os.Lstat(link)
		assert.ErrorIs(t, err, os.ErrNotExist)
		assert.FileExists(t, target)
		assert.FileExists(t, filepath.Join(mediaDir, "external", "video.mp4"))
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

	for _, tc := range []struct {
		name      string
		opts      deleteMediaOpts
		uploadErr error
	}{
		{name: "upload failed", opts: deleteMediaOpts{deleteMedia: true}, uploadErr: errors.New("upload failed")},
		{name: "setting off"},
		{name: "offline", opts: deleteMediaOpts{deleteMedia: true, offline: true}},
	} {
		t.Run("kept when "+tc.name, func(t *testing.T) {
			d := newDeleteMediaTest(t, tc.opts)
			path := d.writeFile(mediaPath, "video")
			d.process(mediaPath, spb.FilesItem_NOW)
			if tc.opts.offline {
				require.Empty(t, d.fileTransfer.Tasks())
			} else {
				d.completeTask(0, tc.uploadErr)
			}
			d.uploader.Finish()
			assert.FileExists(t, path)
		})
	}

	for _, fileType := range []spb.FilesItem_FileType{spb.FilesItem_WANDB, spb.FilesItem_MEDIA} {
		t.Run(
			"kept when a typed "+fileType.String()+" file is also published as eligible",
			func(t *testing.T) {
				d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
				d.fileTransfer.ShouldCompleteImmediately = true
				path := d.writeFile(mediaPath, "video")
				d.publish(&spb.FilesItem{Path: mediaPath, Type: fileType})
				d.process(mediaPath, spb.FilesItem_NOW)
				d.uploader.Finish()
				assert.FileExists(t, path)
			},
		)
	}

	t.Run("unmarked republication cancels cleanup of an in-flight upload", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")
		d.process(mediaPath, spb.FilesItem_NOW)
		d.writeFile(mediaPath, "replacement")
		d.publish(&spb.FilesItem{Path: mediaPath})
		d.completeTask(0, nil)
		require.FileExists(t, path)
		d.completeTask(1, nil)
		d.uploader.Finish()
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

	for _, retention := range []struct {
		name     string
		register func(*deleteMediaTest)
	}{
		{"LIVE", func(d *deleteMediaTest) { d.process(mediaPath, spb.FilesItem_LIVE) }},
		{"END", func(d *deleteMediaTest) { d.process(mediaPath, spb.FilesItem_END) }},
		{"UploadAtEnd", func(d *deleteMediaTest) {
			d.uploader.UploadAtEnd(rel(d.t, mediaPath), filetransfer.RunFileKindMedia)
		}},
	} {
		t.Run("kept when "+retention.name+" precedes NOW", func(t *testing.T) {
			d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
			d.fileTransfer.ShouldCompleteImmediately = true
			path := d.writeFile(mediaPath, "video")
			retention.register(d)
			stubCreateRunFilesOneFile(d.gqlClient, mediaPath)
			d.uploader.UploadRemaining()
			d.uploader.(UploaderTesting).FlushSchedulingForTest()
			require.NotEmpty(t, d.fileTransfer.Tasks())
			require.FileExists(t, path)

			d.writeFile(mediaPath, "updated video")
			d.process(mediaPath, spb.FilesItem_NOW)
			d.uploader.Finish()
			assert.FileExists(t, path)
		})

		t.Run("kept when "+retention.name+" arrives during NOW", func(t *testing.T) {
			d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
			path := d.writeFile(mediaPath, "video")
			d.process(mediaPath, spb.FilesItem_NOW)
			retention.register(d)
			d.completeTask(0, nil)
			if retention.name == "LIVE" {
				d.completeTask(1, nil) // LIVE schedules an immediate upload too.
			}
			d.uploader.Finish()
			assert.FileExists(t, path)
		})
	}

	for _, state := range []string{"batched", "awaiting an upload URL"} {
		t.Run("older transfer cannot delete a NOW that is "+state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDeleteMediaTest(
					t,
					deleteMediaOpts{deleteMedia: true, batchDelay: time.Hour},
				)
				path := d.writeFile(mediaPath, "first")
				d.process(mediaPath, spb.FilesItem_NOW)

				releaseURL := make(chan struct{}, 1)
				defer close(releaseURL)
				d.gqlClient.StubMatchOnce(gomock.Cond(func(any) bool {
					<-releaseURL
					return true
				}), fmt.Sprintf(`{"createRunFiles":{"files":[{"name":%q,"uploadUrl":"url"}]}}`, mediaPath))
				d.writeFile(mediaPath, "second")
				d.uploader.Process(
					&spb.FilesRecord{
						Files: []*spb.FilesItem{{Path: mediaPath, DeleteAfterUpload: true}},
					},
				)
				if state == "awaiting an upload URL" {
					time.Sleep(time.Hour)
					synctest.Wait()
				}
				d.completeTask(0, nil)
				assert.FileExists(t, path)

				releaseURL <- struct{}{}
				d.uploader.(UploaderTesting).FlushSchedulingForTest()
				d.completeTask(1, nil)
				d.uploader.Finish()
				assert.NoFileExists(t, path)
			})
		})
	}

	t.Run("older transfer cannot delete a NOW that failed scheduling", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "first")
		d.process(mediaPath, spb.FilesItem_NOW)
		d.writeFile(mediaPath, "second")
		d.gqlClient.StubMatchWithError(
			gqlmock.WithOpName("CreateRunFiles"),
			errors.New("no upload URL"),
		)
		d.uploader.Process(
			&spb.FilesRecord{Files: []*spb.FilesItem{{Path: mediaPath, DeleteAfterUpload: true}}},
		)
		d.uploader.(UploaderTesting).FlushSchedulingForTest()
		d.completeTask(0, nil)
		assert.FileExists(t, path)

		d.process(mediaPath, spb.FilesItem_NOW)
		d.completeTask(1, nil)
		d.uploader.Finish()
		assert.NoFileExists(t, path)
	})

	t.Run("queued reupload runs even when content matches the preflight hash", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "version 1")
		d.process(mediaPath, spb.FilesItem_NOW)

		bodies := make(chan string, 2)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			bodies <- string(body)
		}))
		defer server.Close()
		client := retryablehttp.NewClient()
		client.RetryMax = 0
		transfer := filetransfer.NewDefaultFileTransfer(
			client, observabilitytest.NewTestLogger(t), filetransfer.NewFileTransferStats(),
		)
		first := d.fileTransfer.Tasks()[0].(*filetransfer.DefaultUploadTask)
		first.Url = server.URL
		// The first transfer reads version 2, then version 1 is published again.
		d.writeFile(mediaPath, "version 2")
		require.NoError(t, transfer.Upload(first))
		require.Equal(t, "version 2", <-bodies)
		d.writeFile(mediaPath, "version 1")
		d.process(mediaPath, spb.FilesItem_NOW)
		require.Len(t, d.fileTransfer.Tasks(), 1)

		d.completeTask(0, nil)
		require.Len(t, d.fileTransfer.Tasks(), 2)
		assert.FileExists(t, path)

		second := d.fileTransfer.Tasks()[1].(*filetransfer.DefaultUploadTask)
		second.Url = server.URL
		require.NoError(t, transfer.Upload(second))
		require.Equal(t, "version 1", <-bodies)
		d.completeTask(1, nil)
		d.uploader.Finish()
		assert.NoFileExists(t, path)
	})

	t.Run("kept until the transfer succeeds", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")
		d.process(mediaPath, spb.FilesItem_NOW)
		require.FileExists(t, path)
		d.completeTask(0, nil)
		assert.NoFileExists(t, path)
		assert.Equal(
			t,
			[]filestream.Update{&filestream.FilesUploadedUpdate{RelativePath: mediaPath}},
			d.fileStream.GetUpdates(),
		)
		d.uploader.Finish()
	})

	t.Run("identical publications need their own upload", func(t *testing.T) {
		d := newDeleteMediaTest(t, deleteMediaOpts{deleteMedia: true})
		path := d.writeFile(mediaPath, "video")
		d.process(mediaPath, spb.FilesItem_NOW)
		d.process(mediaPath, spb.FilesItem_NOW)
		d.completeTask(0, nil)
		assert.FileExists(t, path)
		d.completeTask(1, nil)
		require.NoFileExists(t, path)

		d.writeFile(mediaPath, "video")
		d.process(mediaPath, spb.FilesItem_NOW)
		d.completeTask(2, nil)
		d.uploader.Finish()
		assert.Len(t, d.fileTransfer.Tasks(), 3)
		assert.NoFileExists(t, path)
	})
}
