package utils

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createTestHap(t *testing.T, manifestName, manifestContent string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.hap")
	f, err := os.Create(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	w := zip.NewWriter(f)
	entry, err := w.Create(manifestName)
	require.NoError(t, err)
	_, err = entry.Write([]byte(manifestContent))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return path
}

func TestParseAppMetadataHapStageModel(t *testing.T) {
	hap := createTestHap(t, "module.json", `{"app":{"bundleName":"com.example.harmony","versionName":"2.1.0","versionCode":20100}}`)
	meta, err := ParseAppMetadata(hap)
	require.NoError(t, err)
	assert.Equal(t, "com.example.harmony", meta.PackageName)
	assert.Equal(t, "2.1.0", meta.Version)
	assert.Equal(t, "20100", meta.VersionCode)
}

func TestParseAppMetadataHapFAModel(t *testing.T) {
	hap := createTestHap(t, "config.json", `{"app":{"bundleName":"com.example.fa","version":{"name":"1.0.5","code":105}}}`)
	meta, err := ParseAppMetadata(hap)
	require.NoError(t, err)
	assert.Equal(t, "com.example.fa", meta.PackageName)
	assert.Equal(t, "1.0.5", meta.Version)
	assert.Equal(t, "105", meta.VersionCode)
}
