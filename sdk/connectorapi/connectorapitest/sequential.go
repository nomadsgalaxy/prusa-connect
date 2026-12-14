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

	// fails is set by NewFailingSequentialContent: the reader gives the first
	// failAfter bytes and then returns failWith.
	fails     bool
	failAfter int
	failWith  error
}

// NewSequentialContent returns a content holding data.
func NewSequentialContent(data []byte) *SequentialContent {
	return &SequentialContent{data: bytes.Clone(data)}
}

// NewFailingSequentialContent returns a content holding data that opens as
// NewSequentialContent's does. Its reader gives the first bytes of data, as
// many as after says, and then returns err. Size still reports the whole of
// data, so the driver sees a read that fails before the end of the file. A
// host's read fails the same way when the client sending the file goes away.
// A test sends it to a driver that declares
// connectorapi.VerbFileUploadSequential and checks that the device keeps no
// part of the file. A nil err fails with io.ErrUnexpectedEOF.
//
// It panics unless after is at least 0 and less than the length of data. A
// driver that reads a file to its size never reads past the last byte, so a
// read that fails only there would test nothing.
func NewFailingSequentialContent(data []byte, after int, err error) *SequentialContent {
	if after < 0 || after >= len(data) {
		panic(fmt.Sprintf("connectorapitest: a content of %d bytes cannot fail after %d of them", len(data), after))
	}

	if err == nil {
		err = io.ErrUnexpectedEOF
	}

	content := NewSequentialContent(data)
	content.fails = true
	content.failAfter = after
	content.failWith = err

	return content
}

// Size is the length of the data.
func (c *SequentialContent) Size() int64 { return int64(len(c.data)) }

// Open returns the data from its start the first time it is called at offset
// 0. Any other call returns connectorapi.ErrContentSequential.
func (c *SequentialContent) Open(_ context.Context, offset int64) (io.ReadCloser, error) {
	if c.opens.Add(1) > 1 || offset != 0 {
		return nil, fmt.Errorf("open at offset %d: %w", offset, connectorapi.ErrContentSequential)
	}

	if c.fails {
		return io.NopCloser(io.MultiReader(bytes.NewReader(c.data[:c.failAfter]), failingReader{c.failWith})), nil
	}

	return io.NopCloser(bytes.NewReader(c.data)), nil
}

// failingReader fails every read with err.
type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// Opens is how many times the content was opened, refused opens included.
func (c *SequentialContent) Opens() int64 { return c.opens.Load() }
