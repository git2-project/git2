package dashapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	"github.com/git2-project/git2/internal/httpx"
)

// A job log is sent as server-sent events (FR-56, NFR-14). EventSource
// cannot send the bearer token, so Dash reads the stream with fetch.
//
// Every request ends at 30 s (the router's Timeout and the gateway's
// APITimeout), so one request follows the log for one window, and the
// client asks again from where the last one stopped. The events are:
//
//	event: log    id: offset after the data   data: the bytes, base64
//	event: more   id: offset to resume from   data: {}
//	event: end    id: final size of the log   data: {}
//	event: error  id: offset to resume from   data: {"error": "..."}
//
// The bytes are base64 because a piece of log may end in the middle of a
// UTF-8 character, and an event's data is text. "end" comes once the job
// has finished and every byte was sent; after "more" and "error" the client
// asks again with offset = id. A stream that stops with none of them was
// cut, and the client resumes from the last id it saw.

const (
	// logWindow is how long one request follows a log.
	logWindow = 25 * time.Second
	// logMargin is left before the request's own deadline, so "more" is
	// always sent before the router cuts the response.
	logMargin = 2 * time.Second
)

// streamJobLog answers GET …/jobs/{id}/log?offset=N (StreamJobLog with
// follow).
func (h *Handler) streamJobLog(w http.ResponseWriter, r *http.Request) {
	offset, ok := logOffset(w, r)
	if !ok {
		return
	}
	job, _, ok := h.jobFor(w, r)
	if !ok {
		return
	}

	window := logWindow
	if d, ok := r.Context().Deadline(); ok {
		window = min(window, time.Until(d)-logMargin)
	}
	ctx, cancel := context.WithTimeout(r.Context(), max(window, 0))
	defer cancel()
	stream, err := h.deps.Pipelines.StreamJobLog(ctx, &civ1.StreamJobLogRequest{
		JobId: job.GetId(), Offset: offset, Follow: true,
	})
	if err != nil {
		writeCIError(w, r, err)
		return
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	// Proxies such as nginx would otherwise hold events back.
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	if rc.Flush() != nil {
		return
	}

	next := offset
	for {
		msg, err := stream.Recv()
		switch {
		case errors.Is(err, io.EOF):
			_ = writeEvent(w, rc, "end", next, "{}")
			return
		case err != nil && r.Context().Err() != nil:
			return // the client went away
		case err != nil && ctx.Err() != nil:
			_ = writeEvent(w, rc, "more", next, "{}")
			return
		case err != nil:
			logFault(r, "StreamJobLog", err)
			_ = writeEvent(w, rc, "error", next, `{"error":"ci service unavailable"}`)
			return
		}

		data, start := msg.GetData(), msg.GetOffset()
		if start > next {
			// ci-svc skipped bytes. Resuming from next asks for them again.
			logFault(r, "StreamJobLog", fmt.Errorf("log jumped from offset %d to %d", next, start))
			_ = writeEvent(w, rc, "error", next, `{"error":"the log stream skipped bytes"}`)
			return
		}
		if skip := next - start; skip > 0 {
			// Bytes the client already has.
			if skip >= int64(len(data)) {
				continue
			}
			data = data[skip:]
		}
		next += int64(len(data))
		if writeEvent(w, rc, "log", next, base64.StdEncoding.EncodeToString(data)) != nil {
			return
		}
	}
}

// logOffset reads offset, a byte offset into the log, or answers 400.
func logOffset(w http.ResponseWriter, r *http.Request) (int64, bool) {
	v := r.URL.Query().Get("offset")
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		httpx.Error(w, http.StatusBadRequest, "offset must be a byte offset, 0 or more")
		return 0, false
	}
	return n, true
}

// writeEvent writes one event and sends it on at once.
func writeEvent(w io.Writer, rc *http.ResponseController, event string, id int64, data string) error {
	if _, err := fmt.Fprintf(w, "event: %s\nid: %d\ndata: %s\n\n", event, id, data); err != nil {
		return err
	}
	return rc.Flush()
}
