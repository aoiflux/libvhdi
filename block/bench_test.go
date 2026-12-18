// SPDX-License-Identifier: MIT

package block_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/aoiflux/libvhdi/block"
)

// BenchmarkVHDXPartialBlockRead reads one 2 MiB PARTIALLY_PRESENT block whole,
// which is what hashing a Hyper-V checkpoint does block after block. The file
// backing is where the cost of each ReadAt shows: every one is a system call.
// reads/op counts the reads that reached the image.
func BenchmarkVHDXPartialBlockRead(b *testing.B) {
	const (
		blockSize  = 2 * 1024 * 1024
		sectorSize = 512
		sectors    = blockSize / sectorSize
	)
	layouts := []struct {
		name    string
		present func(s int) bool
	}{
		{"all", func(int) bool { return true }},
		{"runs64", func(s int) bool { return (s/64)%2 == 0 }},
		{"alternating", func(s int) bool { return s%2 == 0 }},
	}

	for _, layout := range layouts {
		img, bat, _, dataOff := partialChunkImage(sectorSize, blockSize, 0,
			[][]bool{sectorMap(sectors, layout.present)})

		for _, backing := range []string{"memory", "file"} {
			b.Run(layout.name+"/"+backing, func(b *testing.B) {
				var r io.ReaderAt = bytes.NewReader(img)
				if backing == "file" {
					path := filepath.Join(b.TempDir(), "partial.vhdx")
					if err := os.WriteFile(path, img, 0o600); err != nil {
						b.Fatal(err)
					}
					f, err := os.Open(path)
					if err != nil {
						b.Fatal(err)
					}
					b.Cleanup(func() { f.Close() })
					r = f
				}

				counter := &countingReaderAt{r: r, dataOff: dataOff}
				br := block.NewVHDXBlockReader(counter, bat, sectorSize)
				buf := make([]byte, blockSize)

				b.SetBytes(blockSize)
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := br.ReadAt(buf, 0); err != nil {
						b.Fatalf("ReadAt: %v", err)
					}
				}
				b.ReportMetric(float64(counter.bitmap+counter.data)/float64(b.N), "reads/op")
			})
		}
	}
}
