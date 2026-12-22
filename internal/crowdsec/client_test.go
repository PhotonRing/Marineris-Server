package crowdsec

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The client's everyday behaviour is tested through the API, against a fake
// CrowdSec (internal/api/fakecrowdsec_test.go). Here: odd answers.
func TestOddAnswersAreToldApart(t *testing.T) {
	const signedIn = `{"token":"t","expire":"2999-01-01T00:00:00Z"}`
	for _, tc := range []struct {
		what   string
		login  func(http.ResponseWriter)
		status int
		body   string
		want   error
	}{
		{"no token", func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{}`)) }, 200, `[]`, ErrFailed},
		{"a failing sign-in", func(w http.ResponseWriter) { w.WriteHeader(500) }, 200, `[]`, ErrFailed},
		{"a page instead of JSON", nil, 200, `<html>`, ErrFailed},
		{"an error without JSON", nil, 502, `<html>`, ErrFailed},
		{"a redirection", nil, 302, ``, ErrFailed},
		{"an account without the right", nil, 403, `{"message":"access forbidden"}`, ErrRefused},
		{"tokens never accepted", nil, 401, `{}`, ErrRefused},
		{"nothing there", nil, 404, `{}`, ErrNotFound},
		{"nothing at all", nil, 200, `null`, nil},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/watchers/login" {
				if tc.login != nil {
					tc.login(w)
					return
				}
				_, _ = w.Write([]byte(signedIn))
				return
			}
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		c := New(srv.URL+"/", func() (string, error) { return "p", nil })
		if err := c.Alerts(context.Background(), AlertFilter{}, func([]Alert, bool) bool { return true }); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.what, err)
		}
		srv.Close()
	}
}

func TestAnUnreadablePasswordIsARefusal(t *testing.T) {
	c := New("http://127.0.0.1:1", func() (string, error) { return "", errors.New("no such file") })
	if err := c.Check(context.Background()); !errors.Is(err, ErrRefused) {
		t.Error(err)
	}
}

// Many callers of a CrowdSec that hangs each wait for one timeout, not for
// their turn.
func TestCallersDoNotQueueBehindASlowSignIn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // or the end of the call is not seen
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := New(srv.URL, func() (string, error) { return "secret-password", nil })
	c.Timeout = 200 * time.Millisecond
	start := time.Now()
	errs := make(chan error)
	for range 10 {
		go func() { errs <- c.Check(context.Background()) }()
	}
	for range 10 {
		if err := <-errs; !errors.Is(err, ErrNotAnswering) || strings.Contains(err.Error(), "secret-password") {
			t.Error(err)
		}
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("10 callers waited %s", took)
	}
}

func TestTimeLeft(t *testing.T) {
	for in, want := range map[string]time.Duration{"1h30m0s": 90 * time.Minute, "-2m17s": 0, "0s": 0, "": 0, "soon": 0} {
		if got := (Decision{Duration: in}).TimeLeft(); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}

func TestAnAllowlistItemHoldsUntilItEnds(t *testing.T) {
	for _, tc := range []struct {
		ends time.Time
		want bool
	}{{time.Time{}, true}, {time.Now().Add(time.Hour), true}, {time.Now().Add(-time.Hour), false}} {
		if got := (AllowlistItem{Expiration: tc.ends}).Holds(); got != tc.want {
			t.Errorf("ending %s: %v", tc.ends, got)
		}
	}
}
