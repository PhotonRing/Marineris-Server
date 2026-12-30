package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/livelogs"
	"github.com/photonring/marineris-server/internal/store"
)

// A live log is sent as Server-Sent Events, in turns: the server ends the answer
// after liveTurn, and the browser asks again from where it was. The session and the
// rights are thus checked again at every turn, by Authelia and here, and nothing is
// kept between two turns.
//
//	event  data
//	lines    [{"container", "service", "at", "output", "text", "styles", "cut"}]
//	marker   {"what", "container", "service", "at", "exit_code", "nothing_runs"}
//	skipped  {"lines"}
//	end      {}: the turn is over, ask again at once
//
// The id of an event is the livelogs.Event.Position, which the browser sends back
// in Last-Event-ID. "end" also comes early, when a container that this User may not
// read joins the view: the next turn is the refusal. An answer that stops without "end" was cut: Marineris shut
// down, or Docker or the connection failed.

// lastWords is how long a browser that reads slowly has to take what was being
// sent when its view ends.
const lastWords = 2 * time.Second

func (s *Server) handleContainerLiveLog(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ref, err := containerRef(r)
	if err != nil {
		return err
	}
	return s.liveLog(w, r, rc, "GET /api/containers/{id}/logs/live", livelogs.View{Container: ref})
}

func (s *Server) handleStackLiveLog(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	st, err := s.actionableStack(r.Context(), r)
	if err != nil {
		return noStackToRead(err)
	}
	return s.liveLog(w, r, rc, "GET /api/stacks/{name}/logs/live", livelogs.View{Stack: st.Name})
}

func (s *Server) handleServiceLiveLog(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	st, svc, err := s.lookupService(r.Context(), r, s.actionableStack)
	if err != nil {
		return noStackToRead(err)
	}
	return s.liveLog(w, r, rc, "GET /api/stacks/{name}/services/{service}/logs/live", livelogs.View{Stack: st.Name, Service: svc})
}

// noStackToRead says in words what ends the view of a stack that is deleted
// meanwhile.
func noStackToRead(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: "there is no stack with this name: it was deleted or renamed"}
	}
	return err
}

// What ends a live log or a download, as the cause of the end of its context.
var (
	errDockerSilent = errors.New("docker does not answer")
	errShutdown     = errors.New("marineris is shutting down")
)

// logRefused is the answer to a live log, or to a download, that could not begin.
func logRefused(ctx context.Context, err error) error {
	var refusal *Error
	var tooMany livelogs.TooMany
	switch cause := context.Cause(ctx); {
	case errors.As(err, &refusal): // found out before the end
		return refusal
	case errors.As(err, &tooMany):
		return &Error{Status: http.StatusTooManyRequests, Code: "too_many", Message: tooMany.Error()}
	case cerrdefs.IsNotFound(err):
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: "there is no container with this name"}
	case cerrdefs.IsNotImplemented(err):
		return &Error{Status: http.StatusConflict, Code: "unreadable", Message: "this log cannot be read: the logging driver of the container (“none”, for example) keeps nothing that Docker can give back"}
	case errors.Is(cause, errDockerSilent):
		return &Error{Status: http.StatusGatewayTimeout, Code: "docker", Message: "Docker does not answer"}
	case errors.Is(cause, errShutdown):
		return &Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "Marineris is shutting down"}
	}
	return dockerErr(err)
}

// liveLog answers with one turn of a view, whose right to read is asked for each
// container. route is that of the request, for the audit log. The error is nil once
// something was sent: the answer has begun.
func (s *Server) liveLog(w http.ResponseWriter, r *http.Request, rc *reqCtx, route string, v livelogs.View) error {
	v.Viewer = strconv.FormatInt(rc.user.ID, 10)
	v.MayRead = func(_ context.Context, c docker.Container) error { return s.mayReadLog(r, rc, route, c) }
	if err := s.requireDocker(); err != nil {
		return err
	}
	if lines := r.URL.Query().Get("lines"); lines != "" {
		n, err := strconv.Atoi(lines)
		if err != nil || n < 1 || n > livelogs.MostLines {
			return badRequest(fmt.Sprintf("lines: must be a number from 1 to %d", livelogs.MostLines))
		}
		v.Lines = n
	}
	v.From = r.Header.Get("Last-Event-ID")

	// The turn is counted from the request, whose session and rights were checked, but
	// it does not end before the first event: until then the answer can be a refusal
	// or an error, and Docker has liveStart to begin.
	asked := time.Now()
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	defer context.AfterFunc(s.liveCtx, func() { cancel(errShutdown) })()
	silent := time.AfterFunc(s.liveStart, func() { cancel(errDockerSilent) })
	defer silent.Stop()
	var turn *time.Timer
	defer func() {
		if turn != nil {
			turn.Stop()
		}
	}()
	// Whoever does not read holds nothing back once the view is over.
	answer := http.NewResponseController(w)
	hurried := make(chan struct{})
	hurry := context.AfterFunc(ctx, func() {
		defer close(hurried)
		_ = answer.SetWriteDeadline(time.Now().Add(lastWords))
	})
	defer func() {
		if !hurry() {
			<-hurried
			_ = answer.SetWriteDeadline(time.Time{}) // the connection serves other requests
		}
	}()

	// What a container writes is shown as text: "<" needs no escape, which would make
	// it six times as long.
	data := json.NewEncoder(w)
	data.SetEscapeHTML(false)
	begun := false
	position := v.From
	send := func(e livelogs.Event) error {
		if !begun {
			begun = true
			silent.Stop()
			turn = time.AfterFunc(max(0, s.liveTurn-time.Since(asked)), func() { cancel(livelogs.ErrTurnOver) })
			w.Header().Set("Content-Type", "text/event-stream")
		}
		position = e.Position
		if _, err := fmt.Fprintf(w, "id: %s\nevent: %s\ndata: ", e.Position, e.Kind); err != nil {
			return err
		}
		if err := data.Encode(e.Data); err != nil { // with the end of the line
			return err
		}
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
		return answer.Flush()
	}
	err := s.liveLogs.Follow(ctx, v, send)
	cause := context.Cause(ctx)
	switch {
	case !begun:
		return logRefused(ctx, err)
	// Docker may answer at the very moment when it no longer has time to.
	case (errors.Is(cause, livelogs.ErrTurnOver) || errors.Is(cause, errDockerSilent)) && s.liveCtx.Err() == nil:
		_ = send(livelogs.Event{Kind: "end", Data: struct{}{}, Position: position})
	default:
		// A container that joined may not be read (MayRead): the next turn is refused,
		// and says why.
		if refusal := (*Error)(nil); errors.As(err, &refusal) {
			_ = send(livelogs.Event{Kind: "end", Data: struct{}{}, Position: position})
		}
	}
	return nil
}

// EndLiveViews ends every live view at once, before Marineris exits.
func (s *Server) EndLiveViews() { s.endLive() }
