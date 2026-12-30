package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/auth"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/livelogs"
)

// The log of a container as a file: all that Docker keeps, sent as it is read. A
// download may last for hours: whoever asked is checked again every liveTurn, as for a
// live log, and what ends it before its end cuts the connection, so that the browser
// tells a failure from a whole file.
//
// A browser does not show why a download is refused. The page thus asks first with
// ?check=1, whose answer is the refusal, or empty.

const downloadRoute = "GET /api/containers/{id}/logs/download"

var (
	errDockerSilent = errors.New("docker does not answer")
	errShutdown     = errors.New("marineris is shutting down")
)

func (s *Server) handleLogDownload(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ref, err := containerRef(r)
	if err != nil {
		return err
	}
	if err := s.requireDocker(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	defer context.AfterFunc(s.liveCtx, func() { cancel(errShutdown) })()

	silent := time.AfterFunc(s.liveStart, func() { cancel(errDockerSilent) })
	d, err := s.liveLogs.Download(ctx, livelogs.View{
		Container: ref, Viewer: strconv.FormatInt(rc.user.ID, 10),
		MayRead: func(_ context.Context, c docker.Container) error { return s.mayReadLog(r, rc, downloadRoute, c) },
	})
	if err != nil {
		return downloadRefused(ctx, err)
	}
	defer d.Close()
	silent.Stop()
	if r.Method == http.MethodHead || r.URL.Query().Has("check") {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": d.Container.Name + "_" + time.Now().UTC().Format(time.DateOnly) + ".log",
	}))
	go s.watchRights(ctx, r, rc, d.Container, cancel)
	answer := http.NewResponseController(w)
	defer context.AfterFunc(ctx, func() { _ = answer.SetWriteDeadline(time.Now()) })()
	if err := d.Send(&steady{ctx: ctx, to: w, answer: answer, wait: s.downloadWait}); err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		s.Log.Info("the download of a log was cut", "container", d.Container.Name, "user", rc.user.Username, "err", err)
		panic(http.ErrAbortHandler) // the one way to cut an answer
	}
	return nil
}

// downloadRefused is the answer to a download that could not begin.
func downloadRefused(ctx context.Context, err error) error {
	var tooMany livelogs.TooMany
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errDockerSilent):
		return &Error{Status: http.StatusGatewayTimeout, Code: "docker", Message: "Docker does not answer"}
	case errors.Is(cause, errShutdown):
		return &Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "Marineris is shutting down"}
	case errors.As(err, &tooMany):
		return &Error{Status: http.StatusTooManyRequests, Code: "too_many", Message: tooMany.Error()}
	case cerrdefs.IsNotFound(err):
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: "there is no container with this name"}
	case cerrdefs.IsNotImplemented(err):
		return &Error{Status: http.StatusConflict, Code: "unreadable", Message: "this log cannot be read: the logging driver of the container (“none”, for example) keeps nothing that Docker can give back"}
	}
	return dockerErr(err)
}

// steady is an answer without a time limit as long as the browser takes some of it
// within wait.
type steady struct {
	ctx    context.Context
	to     io.Writer
	answer *http.ResponseController
	wait   time.Duration
}

func (s *steady) Write(p []byte) (int, error) {
	if err := s.answer.SetWriteDeadline(time.Now().Add(s.wait)); err != nil {
		return 0, err
	}
	// After the deadline, which must not take the place of the one that ctx sets.
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.to.Write(p)
}

// watchRights cuts a download once whoever asked for it may no longer read the log.
func (s *Server) watchRights(ctx context.Context, r *http.Request, rc *reqCtx, c docker.Container, cut context.CancelCauseFunc) {
	tick := time.NewTicker(s.liveTurn)
	defer tick.Stop()
	unanswered := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		err := s.mayStillRead(ctx, r, rc, c)
		if errors.Is(err, errAutheliaSilent) {
			// It restarts when its configuration changes.
			if unanswered++; unanswered < 3 {
				continue
			}
		}
		if err != nil {
			cut(err)
			return
		}
		unanswered = 0
	}
}

// mayStillRead asks again, for a request that goes on, all that it was asked at its
// start: the sign-in, the session, the User and their rights.
func (s *Server) mayStillRead(ctx context.Context, r *http.Request, rc *reqCtx, c docker.Container) error {
	se, u, err := s.Sessions.Reload(ctx, rc.session)
	if err != nil {
		return err
	}
	if refusal := signInRefused(u); refusal != nil {
		return refusal
	}
	settings, err := s.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	now := &reqCtx{listener: rc.listener, session: se, user: u, settings: settings}
	if allowed, err := s.allowed(ctx, u, Administrator); err != nil {
		return err
	} else if !allowed {
		s.audit(r, now, errNotAllowed.Code, downloadRoute, false, r.URL.Path)
		return errNotAllowed
	}
	if err := s.mayReadLog(r, now, downloadRoute, c); err != nil {
		return err
	}
	if rc.listener == Edge && rc.settings.UIProtectWithAuthelia && settings.UIProtectWithAuthelia {
		return s.stillSignedIn(ctx, r, u.Username)
	}
	return nil
}

var errAutheliaSilent = errors.New("authelia does not answer")

// stillSignedIn asks Authelia what Caddy asked it for this request (forwardAuth,
// internal/caddy): whether the sign-in it came with still holds.
func (s *Server) stillSignedIn(ctx context.Context, r *http.Request, username string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(s.Config.AutheliaURL, "/")+"/api/authz/forward-auth", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Forwarded-Method", r.Method)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", r.Host)
	req.Header.Set("X-Forwarded-Uri", r.URL.RequestURI())
	req.Header.Set("X-Forwarded-For", auth.ClientIP(r))
	req.Header["Cookie"] = r.Header["Cookie"]
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", errAutheliaSilent, err)
	}
	res.Body.Close()
	switch {
	case res.StatusCode >= 500:
		return fmt.Errorf("%w: HTTP %d", errAutheliaSilent, res.StatusCode)
	case res.StatusCode != http.StatusOK || !strings.EqualFold(res.Header.Get("Remote-User"), username):
		return auth.ErrNoSession
	}
	return nil
}
