package runhistoryreader

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParquetCacheIdentity(t *testing.T) {
	const object = "https://storage.example/bucket/part.parquet"
	for _, test := range []struct {
		name      string
		signing   string
		refreshed string
		version   string
	}{
		{"GCS V4", "X-Goog-Signature=first&X-Goog-Date=one", "X-Goog-Signature=second&X-Goog-Date=two", "generation"},
		{"GCS V2", "GoogleAccessId=account&Expires=1&Signature=first", "GoogleAccessId=account&Expires=2&Signature=second", "generation"},
		{"S3 V4", "X-Amz-Signature=first&X-Amz-Date=one", "X-Amz-Signature=second&X-Amz-Date=two", "versionId"},
		{"S3 V2", "AWSAccessKeyId=account&Expires=1&Signature=first", "AWSAccessKeyId=account&Expires=2&Signature=second", "versionId"},
		{"Azure SAS", "sv=1&sig=first&se=one", "sv=1&sig=second&se=two", "snapshot"},
	} {
		t.Run(test.name, func(t *testing.T) {
			signedURL := object + "?" + test.version + "=1&" + test.signing
			refreshedURL := object + "?" + test.version + "=1&" + test.refreshed
			advancedURL := object + "?" + test.version + "=2&" + test.refreshed

			identity := parquetCacheIdentity(signedURL)
			assert.Equal(t, identity, parquetCacheIdentity(refreshedURL))
			assert.NotEqual(t, identity, parquetCacheIdentity(advancedURL))
			assert.NotEqual(t, identity, parquetCacheIdentity(refreshedURL+"&other=1"))
		})
	}
}
