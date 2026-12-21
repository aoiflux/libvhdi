// SPDX-License-Identifier: MIT

package reader

import (
	"fmt"
	"io"
)

// fullReads holds a caller's reader to the io.ReaderAt contract, under which a
// read that returns fewer bytes than asked must say why.
//
// The parsers and block readers check the error alone, as the contract allows.
// A reader that breaks it, returning a short count with a nil error, leaves
// the rest of the buffer as it was: a sector bitmap read that way marks written
// sectors absent, and a payload read returns stale bytes as disk content. Every
// read from a caller's reader therefore passes through here, and a shortfall
// with no error becomes one.
type fullReads struct {
	r io.ReaderAt
}

// requireFullReads wraps r, unless it is wrapped already.
func requireFullReads(r io.ReaderAt) io.ReaderAt {
	if _, ok := r.(fullReads); ok {
		return r
	}
	return fullReads{r: r}
}

func (f fullReads) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.r.ReadAt(p, off)
	if err == nil && n < len(p) {
		return n, fmt.Errorf("libvhdi: source returned %d of %d bytes at offset %d with no error: %w",
			n, len(p), off, io.ErrUnexpectedEOF)
	}
	return n, err
}
