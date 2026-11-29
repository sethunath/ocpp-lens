package reader_test

import (
	"testing"

	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/reader/readertest"
)

func TestFileReaderConformance(t *testing.T) {
	r, _, err := reader.LoadDir("../../testdata/samples")
	if err != nil {
		t.Fatal(err)
	}
	readertest.Run(t, "../../testdata/samples", r)
}
