package cli_test

import (
	"testing"

	"github.com/baalimago/duls/internal/integrationtest/itest"
)

// TestMain writes the trees the store scenarios need settled while the
// binary builds (architecture/testing.md).
func TestMain(m *testing.M) {
	itest.Main(m,
		itest.Tree{Name: "outline", Files: outlineFiles},
		itest.Tree{Name: "outline-store-inside", Files: outlineFiles, Written: true},
	)
}
