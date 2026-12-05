package compressor_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blackbirdworks/loki-prune/pkg/compressor"
)

func createCompressorBenchTree(b *testing.B, fileCount int) string {
	b.Helper()
	src := filepath.Join(b.TempDir(), "src")
	payload := []byte(strings.Repeat("loki-log-chunk-payload-data-0123456789\n", 16))

	for i := range fileCount {
		subDir := filepath.Join(src, fmt.Sprintf("sub-%d", i%5))
		if err := os.MkdirAll(subDir, 0750); err != nil {
			b.Fatal(err)
		}
		filePath := filepath.Join(subDir, fmt.Sprintf("chunk-%d.log", i))
		if err := os.WriteFile(filePath, payload, 0600); err != nil {
			b.Fatal(err)
		}
	}

	return src
}

func benchmarkCompressDirectory(b *testing.B, compType string, level int) {
	b.Helper()
	src := createCompressorBenchTree(b, 50)
	comp, err := compressor.New(compType, level)
	if err != nil {
		b.Fatal(err)
	}
	outDir := b.TempDir()
	dst := filepath.Join(outDir, "archive"+comp.Extension())

	b.ResetTimer()
	b.ReportAllocs()

	for b.Loop() {
		if compErr := comp.CompressDirectory(src, dst); compErr != nil {
			b.Fatal(compErr)
		}
	}
}

func BenchmarkCompressDirectory_Zstd(b *testing.B) {
	benchmarkCompressDirectory(b, "zstd", 1)
}

func BenchmarkCompressDirectory_Gzip(b *testing.B) {
	benchmarkCompressDirectory(b, "gzip", 1)
}

func BenchmarkCompressDirectory_Zip(b *testing.B) {
	benchmarkCompressDirectory(b, "zip", 1)
}
