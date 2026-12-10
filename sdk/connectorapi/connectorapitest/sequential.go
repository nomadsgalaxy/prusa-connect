package connectorapitest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sync/atomic"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// SequentialContent is a connectorapi.Content that opens once, at offset 0,
// as a host may give it to a driver that declares
// connectorapi.VerbFileUploadSequential. A test sends it to such a driver and
// reads Opens: one open for a file the driver took, none for a file it
// refused.
type SequentialContent struct {
	data  []byte
	opens atomic.Int64
}

// NewSequentialContent returns a content holding data.
func NewSequentialContent(data []byte) *SequentialContent {
	return &SequentialContent{data: bytes.Clone(data)}
}

// Size is the length of the data.
func (c *SequentialContent) Size() int64 { return int64(len(c.data)) }

// Open returns the data from its start the first time it is called at offset
// 0. Any other call returns connectorapi.ErrContentSequential.
func (c *SequentialContent) Open(_ context.Context, offset int64) (io.ReadCloser, error) {
	if c.opens.Add(1) > 1 || offset != 0 {
		return nil, fmt.Errorf("open at offset %d: %w", offset, connectorapi.ErrContentSequential)
	}

	return io.NopCloser(bytes.NewReader(c.data)), nil
}

// Opens is how many times the content was opened, refused opens included.
func (c *SequentialContent) Opens() int64 { return c.opens.Load() }
