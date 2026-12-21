// SPDX-License-Identifier: MIT

package hfs

import "testing"

// TestDefaultWalkIsStrict pins that the catalog walk fails at the first record,
// node or leaf it cannot deliver. libhfs walks strictly by default from v0.4.1,
// and the option says so here rather than leaving it to a library default.
// libhfs's own tests cover what the option does; this one covers that the
// adapter asks for it.
func TestDefaultWalkIsStrict(t *testing.T) {
	if !strictWalkOptions().StopOnReadError {
		t.Error("StopOnReadError is off, so a lost catalog record could leave the walk in silence")
	}
}
