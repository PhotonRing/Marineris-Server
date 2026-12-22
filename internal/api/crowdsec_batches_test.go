package api

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// However many Bans there are and however long the requests that led to them,
// each one is listed, found and lifted.
func TestEveryBanIsReadWhateverTheBatches(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what            string
		batch           int
		maxAnswer       int64
		inTheSameSecond bool
	}{
		{what: "one second apart", batch: 7},
		{what: "all in the same second", batch: 7, inTheSameSecond: true},
		{what: "one at a time", batch: 1},
		// 20 kB an alert: a batch of 50 is too long, and so are all in one answer.
		{what: "long requests", batch: 50, maxAnswer: 256 << 10},
	} {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			e, bob := crowdsecEnv(t)
			e.crowdsecClient.Batch = tc.batch
			if tc.maxAnswer != 0 {
				e.crowdsecClient.MaxAnswer = tc.maxAnswer
			}
			const count = 60
			for i := range count {
				ago := time.Hour
				if !tc.inTheSameSecond {
					ago -= time.Duration(i/2) * time.Second // two in each second
				}
				e.crowdsec.detect(fakeDetection{ago: ago, value: fmt.Sprintf("198.51.100.%d", i), ban: true, left: time.Hour,
					requests: []string{"app.example.com /" + strings.Repeat("x", 20000)}})
				// In between, Detections whose Ban has ended.
				e.crowdsec.detect(fakeDetection{ago: ago, value: fmt.Sprintf("203.0.113.%d", i), ban: true, left: -time.Minute})
			}
			listed := map[any]bool{}
			for _, b := range mustDo(t, bob, "GET", bansPath, nil).array() {
				listed[b["address"]] = true
			}
			for i := range count {
				if address := fmt.Sprintf("198.51.100.%d", i); !listed[address] {
					t.Errorf("%s is not listed", address)
				}
			}
			if len(listed) != count {
				t.Errorf("%d Bans of %d", len(listed), count)
			}
			// The oldest, in the last batch.
			if r := mustDo(t, bob, "GET", bansPath+"/search?address=198.51.100.0", nil); r.Body["banned"] != true || !strings.Contains(string(r.Raw), `"by":"server"`) {
				t.Errorf("search: %s", r.Raw)
			}
			if r := lift(bob, "198.51.100.0"); r.Status != 200 {
				t.Errorf("lift: %d %s", r.Status, r.Raw)
			}
			if lines, _ := detections(t, bob, "address=198.51.100.0/24"); len(lines) != 50 {
				t.Errorf("%d Detections on the first page", len(lines))
			}
		})
	}
}

// An alert that is too long by itself is an error, never a shorter list.
func TestBansThatCannotAllBeReadAreAnError(t *testing.T) {
	t.Parallel()
	e, bob := crowdsecEnv(t)
	e.crowdsecClient.MaxAnswer = 64 << 10
	e.crowdsec.detect(fakeDetection{ban: true, left: time.Hour, requests: []string{"app.example.com /" + strings.Repeat("x", 100000)}})
	e.crowdsec.add(0, fakeBan{value: "192.0.2.1", left: time.Hour})
	if r := bob.do("GET", bansPath, nil); r.Status != 502 || r.code() != "crowdsec_failed" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	// In the same second, more of them than an answer may hold.
	e.crowdsec.set(func(f *fakeCrowdSec) { f.alerts = nil })
	at := time.Now().Add(-time.Hour)
	for i := range 10 {
		e.crowdsec.detect(fakeDetection{value: fmt.Sprintf("192.0.2.%d", i), ban: true, left: time.Hour, requests: []string{"app.example.com /" + strings.Repeat("x", 20000)}})
	}
	e.crowdsec.set(func(f *fakeCrowdSec) {
		for _, a := range f.alerts {
			a.created = at
		}
	})
	if r := bob.do("GET", bansPath, nil); r.Status != 502 || r.code() != "crowdsec_failed" {
		t.Errorf("in the same second: %d %s", r.Status, r.Raw)
	}
}
