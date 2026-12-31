package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

// answerLog keeps every answer the clients of a test server got.
type answerLog struct {
	mu  sync.Mutex
	got []keptAnswer
}

type keptAnswer struct {
	request string
	status  int
	raw     []byte
}

func (a *answerLog) keep(request string, status int, raw []byte) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.got = append(a.got, keptAnswer{request, status, raw})
}

// wantNowhere searches what the server told since it started for secrets, such
// as the password of a Network share: every answer to the clients of the test,
// what it logged, the audit log, the Alerts and what the webhooks got. Only the
// "compose" and "env" of a stack, the file and .env that its page shows, may
// hold them. Give each part of a secret that must not show by itself.
func (e *env) wantNowhere(reader *client, secrets ...string) {
	e.t.Helper()
	e.srv.Wait()
	for _, path := range []string{"/api/audit", "/api/alerts", "/api/alerts/history", "/api/stacks", "/api/volumes", "/api/containers"} {
		mustDo(e.t, reader, "GET", path, nil)
	}
	look := func(where, text string) {
		e.t.Helper()
		for _, s := range secrets {
			if strings.Contains(text, s) {
				e.t.Errorf("%s holds %q: %s", where, s, text)
			}
		}
	}
	e.answers.mu.Lock()
	got := slices.Clone(e.answers.got)
	e.answers.mu.Unlock()
	for _, a := range got {
		look(fmt.Sprintf("the answer to %s (%d)", a.request, a.status), textOf(a))
	}
	look("the server's log", e.log.String())
	for _, line := range e.audited("", "%s %s %s %v %s") {
		look("the audit log", line)
	}
	e.receiver.mu.Lock()
	sent := slices.Clone(e.receiver.all)
	e.receiver.mu.Unlock()
	for _, m := range sent {
		look("a message to a webhook", m.URI+" "+m.Body)
	}
}

// textOf is the text of an answer, its strings as they are read, without the file
// and .env of the stack it is about.
func textOf(a keptAnswer) string {
	var body any
	if json.Unmarshal(a.raw, &body) != nil {
		return string(a.raw)
	}
	if _, path, _ := strings.Cut(a.request, " "); strings.HasPrefix(path, "/api/stacks") {
		if stack, ok := body.(map[string]any); ok {
			delete(stack, "compose")
			delete(stack, "env")
		}
	}
	var out strings.Builder
	var write func(v any)
	write = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				out.WriteString(k + ": ")
				write(e)
			}
		case []any:
			for _, e := range x {
				write(e)
			}
		default:
			fmt.Fprintln(&out, x)
		}
	}
	write(body)
	return out.String()
}

// The search finds what it is there to find.
func TestTheSearchForSecrets(t *testing.T) {
	t.Parallel()
	stack := `{"compose": "Zebra1", "env": "P=Zebra1", "findings": [{"value": "a \"b\""}]}`
	if got := textOf(keptAnswer{request: "GET /api/stacks/home", raw: []byte(stack)}); strings.Contains(got, "Zebra1") || !strings.Contains(got, `a "b"`) {
		t.Errorf("a stack: %s", got)
	}
	for request, raw := range map[string]string{
		"GET /api/stacks/home": `{"findings": [{"env": "Zebra1"}]}`,
		"GET /api/audit":       `{"env": "Zebra1"}`,
		"GET /api/other":       `not JSON: Zebra1`,
	} {
		if got := textOf(keptAnswer{request: request, raw: []byte(raw)}); !strings.Contains(got, "Zebra1") {
			t.Errorf("%s: %s", request, got)
		}
	}
}
