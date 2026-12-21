//go:build !wandb_no_cloud_references

package tensorboard

import (
	// Imported for the side-effect of registering blob.OpenBucket() providers.
	_ "gocloud.dev/blob/azureblob"
	_ "gocloud.dev/blob/gcsblob"
	_ "gocloud.dev/blob/s3blob"
)
