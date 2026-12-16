package runfiles

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRemoveIfUnchangedRestoresReplacement(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	require.NoError(t, err)
	defer root.Close()

	const path = "media/image.png"
	require.NoError(t, root.Mkdir("media", 0o700))
	require.NoError(t, root.WriteFile(path, []byte("old"), 0o600))
	require.NoError(t, root.WriteFile("replacement", []byte("new"), 0o600))

	// The SDK replaces the entry after removeLocalFile's check but before the claim.
	uploaded, err := root.Lstat(path)
	require.NoError(t, err)
	require.NoError(t, root.Rename("replacement", path))
	require.NoError(t, removeIfUnchanged(root, path, uploaded))

	body, err := root.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "new", string(body))
}
