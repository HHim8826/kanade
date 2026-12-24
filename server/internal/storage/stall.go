package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// stallAfter is how long a body may stand still, either way, before its request is given up, as with
// Drive (gdrive.ErrStalled, #149): a server that stops halfway with the connection open would hold
// an import, a move or a song being cached for good. A variable for the tests.
var stallAfter = 2 * time.Minute

var errStalled = errors.New("it stopped sending or taking data")

// unstalling gives up requests whose body stands still. The time between the reads of an answer is
// its reader's own; waiting for the answer to begin is bounded by the transport.
type unstalling struct{ next http.RoundTripper }

func (t unstalling) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	w := &bodyWatch{ctx: ctx, cancel: cancel}
	w.timer = time.AfterFunc(stallAfter, func() { cancel(errStalled) })
	w.timer.Stop() // until a body moves
	req = req.WithContext(ctx)
	if req.Body != nil && req.Body != http.NoBody {
		req.Body = &sentBody{req.Body, w}
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		err = w.why(err)
		w.end()
		return nil, err
	}
	resp.Body = &readBody{resp.Body, w}
	return resp, nil
}

type bodyWatch struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
}

func (w *bodyWatch) end() {
	w.timer.Stop()
	w.cancel(nil)
}

func (w *bodyWatch) why(err error) error {
	if err != nil && err != io.EOF && context.Cause(w.ctx) == errStalled {
		return offline("the storage location: %v", errStalled)
	}
	return err
}

type readBody struct {
	io.ReadCloser
	w *bodyWatch
}

func (b *readBody) Read(p []byte) (int, error) {
	b.w.timer.Reset(stallAfter)
	n, err := b.ReadCloser.Read(p)
	b.w.timer.Stop()
	return n, b.w.why(err)
}

func (b *readBody) Close() error {
	err := b.ReadCloser.Close()
	b.w.end()
	return err
}

// sentBody is a request's body as the transport takes it: the time between its reads is the time the
// connection would not take more.
type sentBody struct {
	io.ReadCloser
	w *bodyWatch
}

func (b *sentBody) Read(p []byte) (int, error) {
	b.w.timer.Stop()
	n, err := b.ReadCloser.Read(p)
	if err == nil {
		b.w.timer.Reset(stallAfter)
	}
	return n, err
}

func (b *sentBody) Close() error {
	b.w.timer.Stop()
	return b.ReadCloser.Close()
}
