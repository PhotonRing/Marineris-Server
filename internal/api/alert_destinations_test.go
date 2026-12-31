package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// hooked is a server whose Alerts go to webhooks, all on the fake receiver, each
// at the path of its name.
type hooked struct {
	*measured
	ids map[string]string // the Destinations, by name
}

// newHooked adds the webhooks. Nothing is sent to them until the test chooses them.
func newHooked(t *testing.T, names ...string) *hooked {
	t.Helper()
	h := &hooked{newMeasured(t), map[string]string{}}
	for _, name := range names {
		h.add(name)
	}
	return h
}

func (h *hooked) add(name string) {
	h.t.Helper()
	h.ids[name] = fmt.Sprintf("webhook:%v", addWebhook(h.t, h.admin, name, "https://"+receiverHost+"/"+name, "")["id"])
}

func (h *hooked) webhook(name, rest string) string {
	return webhookPath(strings.TrimPrefix(h.ids[name], "webhook:"), rest)
}

func (h *hooked) sentTo(critical, warning []string) {
	h.t.Helper()
	ids := func(names []string) []string {
		out := []string{}
		for _, name := range names {
			id := h.ids[name]
			if id == "" {
				id = name
			}
			out = append(out, id)
		}
		return out
	}
	h.choose(map[string]any{"critical_to": ids(critical), "warning_to": ids(warning)})
}

// refuses makes these webhooks answer 403, and the others work.
func (h *hooked) refuses(names ...string) {
	h.receiver.answers(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(names, r.URL.Path[1:]) {
			w.WriteHeader(http.StatusForbidden)
		}
	})
}

// wantSent compares the messages since the last call, in the order of the names,
// each as "name event: level title, subject value; ...".
func (h *hooked) wantSent(what string, want ...string) {
	h.t.Helper()
	var got []string
	for _, r := range h.receiver.messages() {
		var m struct {
			Event  string
			Alerts []struct{ Event, Level, Title, Subject, Value string }
		}
		if err := json.Unmarshal([]byte(r.Body), &m); err != nil {
			h.t.Fatal(err)
		}
		var said []string
		for _, a := range m.Alerts {
			one := strings.TrimSpace(fmt.Sprintf("%s %s, %s %s", a.Level, a.Title, a.Subject, a.Value))
			if a.Event != m.Event {
				one = a.Event + " " + one
			}
			said = append(said, one)
		}
		got = append(got, r.URI[1:]+" "+m.Event+": "+strings.Join(said, "; "))
	}
	slices.SortStableFunc(got, func(a, b string) int {
		return strings.Compare(strings.Fields(a)[0], strings.Fields(b)[0])
	})
	if !slices.Equal(got, want) {
		h.t.Fatalf("%s:\n%q, want\n%q", what, got, want)
	}
}

const (
	warned   = " opened: warning Disk nearly full, Marineris's data 91 %"
	alarmed  = " opened: critical Disk nearly full, Marineris's data 96 %"
	recalled = " reminder: warning Disk nearly full, Marineris's data 91 %"
	overWarn = " resolved: warning Disk nearly full, Marineris's data"
	overCrit = " resolved: critical Disk nearly full, Marineris's data"
)

func TestAnAlertGoesToTheWebhooksOfItsLevel(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "day", "night", "unused")
	h.sentTo([]string{"night"}, []string{"day"})
	h.disk("", 91)
	h.round(time.Minute)
	h.wantSent("a warning", "day"+warned)
	h.disk("", 96)
	h.round(time.Minute)
	h.wantSent("it rises", "night"+alarmed)
	h.disk("", 50)
	h.round(time.Minute)
	h.wantSent("its end, where it was sent", "day"+overCrit, "night"+overCrit)

	h.disk("", 96)
	h.round(time.Minute)
	h.wantSent("critical from the start", "night"+alarmed)
	h.disk("", 50)
	h.round(time.Minute)
	h.wantSent("its end", "night"+overCrit)
}

// What waits for a Destination that the Alert no longer has goes to those it has.
func TestAnAlertThatNobodyWasToldOfFollowsItsDestinations(t *testing.T) {
	t.Parallel()
	const lowered = " opened: warning Disk nearly full, Marineris's data 92 %"
	t.Run("its level goes down", func(t *testing.T) {
		t.Parallel()
		h := newHooked(t, "day", "night")
		h.sentTo([]string{"night"}, []string{"day"})
		h.disk("", 96)
		h.disk("", 92)
		h.round(time.Minute)
		h.wantSent("before the first message", "day"+lowered)
		h.disk("", 50)
		h.round(time.Minute)
		h.wantSent("its end", "day"+overWarn)

		h.refuses("night")
		h.disk("", 96)
		h.round(time.Minute)
		h.wantSent("night fails", "night"+alarmed)
		h.disk("", 92)
		h.wantSent("during the hour of tries", "day"+lowered)
		h.during(2 * time.Hour)
		h.wantSent("once")
	})
	t.Run("somebody was told", func(t *testing.T) {
		t.Parallel()
		h := newHooked(t, "day", "night", "both")
		h.sentTo([]string{"night", "both"}, []string{"day"})
		h.refuses("night")
		h.disk("", 96)
		h.round(time.Minute)
		h.wantSent("one of the two has it", "both"+alarmed, "night"+alarmed)
		h.disk("", 92)
		h.during(time.Hour)
		h.wantSent("a level that goes down says nothing")
	})
	t.Run("another one replaces it", func(t *testing.T) {
		t.Parallel()
		h := newHooked(t, "former", "next")
		h.sentTo(nil, []string{"former"})
		h.refuses("former")
		h.disk("", 91)
		h.round(time.Minute)
		h.wantSent("it fails", "former"+warned)
		h.sentTo(nil, []string{"next"})
		h.round(10 * time.Second)
		h.wantSent("replaced", "next"+warned)
		h.disk("", 50)
		h.round(time.Minute)
		h.wantSent("its end", "next"+overWarn)
	})
	t.Run("muted meanwhile", func(t *testing.T) {
		t.Parallel()
		h := newHooked(t, "day", "night")
		h.sentTo([]string{"night"}, []string{"day"})
		h.disk("", 96)
		alert := "/api/alerts/" + h.openAlerts()[0]["id"].(string)
		mustDo(t, h.admin, "POST", alert+"/mute", nil)
		h.disk("", 92)
		h.round(time.Hour)
		h.wantSent("muted")
		mustDo(t, h.admin, "POST", alert+"/unmute", nil)
		h.round(10 * time.Second)
		h.wantSent("unmuted", "day"+lowered)
	})
}

func TestTheWebhooksAreOfferedAsDestinations(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "Phone", "Chat")
	h.has(testUser, "") // e-mail stays chosen, and says why it cannot go out
	if got, want := fmt.Sprint(alertSettingsOf(t, h.admin).Destinations), fmt.Sprintf("[{email E-mail} {%s Chat} {%s Phone}]", h.ids["Chat"], h.ids["Phone"]); got != want {
		t.Errorf("offered: %s, want %s", got, want)
	}
	used := func() string {
		t.Helper()
		var out []string
		for _, w := range webhookList(t, h.admin) {
			out = append(out, fmt.Sprintf("%v %v", w["name"], w["used"]))
		}
		return strings.Join(out, ", ")
	}
	if got := used(); got != "Chat false, Phone false" {
		t.Errorf("at first: %s", got)
	}
	h.sentTo([]string{"Phone", "email"}, []string{"Phone"})
	if got := used(); got != "Chat false, Phone true" {
		t.Errorf("chosen: %s", got)
	}
	mustDo(t, h.admin, "DELETE", h.webhook("Phone", ""), nil)
	v := alertSettingsOf(t, h.admin)
	if !slices.Equal(v.CriticalTo, []string{"email"}) || len(v.WarningTo) != 0 || len(v.Destinations) != 2 {
		t.Errorf("deleted: %+v", v)
	}
	if r := h.admin.do("PUT", alertSettingsPath, map[string]any{"warning_to": []string{h.ids["Phone"]}}); r.Status != http.StatusBadRequest || !strings.Contains(string(r.Raw), `"field":"warning_to"`) {
		t.Errorf("chosen once deleted: %d %s", r.Status, r.Raw)
	}
	// The next one is not taken for it.
	h.add("Tablet")
	if got := used(); got != "Chat false, Tablet false" || h.ids["Tablet"] == h.ids["Phone"] {
		t.Errorf("a new one: %s, %v", got, h.ids)
	}
	if got := h.audited("alert.settings", "%[5]s"); !slices.Equal(got, []string{"critical Alerts sent to: E-mail → E-mail, Phone; warnings sent to: E-mail → Phone"}) {
		t.Errorf("audit log: %q", got)
	}
	if got := auditOf(t, h.env, "webhook.delete")[0].Details; got != receiverHost+"; no longer a Destination of the Alerts" {
		t.Errorf("audit log: %q", got)
	}
}

// tries are the minutes between a failed send and each of the next ones.
var tries = []time.Duration{1, 2, 4, 8, 15, 30}

func TestAFailedSendIsTriedAgainForAnHour(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone")
	h.sentTo(nil, []string{"phone"})
	h.refuses("phone")
	h.disk("", 91)
	h.round(time.Minute)
	h.wantSent("at once", "phone"+warned)
	for _, after := range tries {
		h.round(after*time.Minute - 10*time.Second)
		h.wantSent(fmt.Sprintf("just before %d minutes", after))
		h.round(10 * time.Second)
		h.wantSent(fmt.Sprintf("%d minutes later", after), "phone"+warned)
	}
	h.refuses()
	h.during(time.Hour)
	h.wantSent("dropped")
	h.disk("", 50)
	h.round(time.Minute)
	h.wantSent("the end of what was not told")
}

func TestAShortOutageLosesNothing(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone")
	h.sentTo([]string{"phone"}, []string{"phone"})
	h.refuses("phone")
	h.disk("", 91)
	h.round(time.Minute)
	h.round(time.Minute)
	h.wantSent("twice", "phone"+warned, "phone"+warned)
	h.restartMarineris()
	h.disks(map[string]string{"films": "8:17"})
	h.disk("films", 93)
	h.disk("", 92)
	h.refuses()
	h.round(90 * time.Second)
	h.wantSent("after a restart, with the facts of the moment and what came since",
		"phone opened: warning Disk nearly full, Marineris's data 92 %; warning Disk nearly full, films 93 %")

	// The end of an Alert that was told has an hour of its own.
	h.refuses("phone")
	h.disk("", 50)
	h.round(time.Minute)
	h.wantSent("its end", "phone"+overWarn)
	for _, after := range tries[:5] {
		h.round(after * time.Minute)
	}
	h.receiver.messages()
	h.refuses()
	h.round(30 * time.Minute)
	h.wantSent("an hour later", "phone"+overWarn)
	h.during(time.Hour)
	h.wantSent("once")
}

func TestARiseIsTriedForAnHourOfItsOwn(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone")
	h.sentTo([]string{"phone"}, []string{"phone"})
	h.refuses("phone")
	h.disk("", 91)
	h.round(time.Minute)
	for _, after := range tries[:5] {
		h.round(after * time.Minute)
	}
	h.disk("", 96)
	h.receiver.messages()
	h.round(time.Minute)
	h.wantSent("a minute after it rose", "phone"+alarmed)
	h.disk("", 50)
	h.refuses()
	h.round(time.Minute)
	h.wantSent("over before it was told", "phone"+overCrit)
}

func TestAMutedAlertIsNotTriedAgain(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone")
	h.sentTo(nil, []string{"phone"})
	h.refuses("phone")
	h.disk("", 91)
	h.round(time.Minute)
	h.receiver.messages()
	alert := "/api/alerts/" + h.openAlerts()[0]["id"].(string)
	mustDo(t, h.admin, "POST", alert+"/mute", nil)
	h.during(2 * time.Hour)
	h.wantSent("muted")
	h.wantAlerts("nothing failed for an hour", "warning "+dataDisk+" is 91 % full.")
	h.refuses()
	mustDo(t, h.admin, "POST", alert+"/unmute", nil)
	h.round(10 * time.Second)
	h.wantSent("unmuted", "phone"+warned)
}

func TestARecallADay(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone", "chat")
	h.sentTo([]string{"phone"}, []string{"phone", "chat"})
	h.disks(map[string]string{"films": "8:17", "music": "8:33"})
	h.disk("", 91)
	h.round(time.Minute)
	h.round(10 * time.Hour)
	h.disk("films", 96)
	h.disk("music", 92)
	h.round(time.Minute)
	h.wantSent("both opened", "chat"+warned, "chat opened: warning Disk nearly full, music 92 %",
		"phone"+warned, "phone opened: critical Disk nearly full, films 96 %; warning Disk nearly full, music 92 %")
	for _, a := range h.openAlerts() {
		if strings.Contains(fmt.Sprint(a["message"]), "music") {
			mustDo(t, h.admin, "POST", fmt.Sprintf("/api/alerts/%s/mute", a["id"]), nil)
		}
	}
	h.round(13*time.Hour + 58*time.Minute)
	h.wantSent("not yet a day")
	h.round(time.Minute)
	all := " reminder: warning Disk nearly full, Marineris's data 91 %; critical Disk nearly full, films 96 %"
	h.wantSent("a day after the first, without the muted one", "chat"+recalled, "phone"+all)
	h.restartMarineris()
	h.round(23*time.Hour + 59*time.Minute)
	h.wantSent("once a day, whatever the others")
	h.round(time.Minute)
	h.wantSent("the next day", "chat"+recalled, "phone"+all)
	h.disk("", 50)
	h.round(time.Minute)
	h.wantSent("its end", "chat"+overWarn, "phone"+overWarn)
}

func TestWhatWasDroppedIsRecalledTheNextDay(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone")
	h.sentTo(nil, []string{"phone"})
	h.refuses("phone")
	h.disk("", 91)
	h.during(3 * time.Hour)
	h.receiver.messages()
	h.round(21 * time.Hour)
	h.wantSent("a day later", "phone"+recalled)
	h.during(3 * time.Hour)
	if got := len(h.receiver.messages()); got != len(tries) {
		t.Errorf("a reminder is tried %d times more", got)
	}
	h.refuses()
	h.round(21 * time.Hour)
	h.wantSent("the day after", "phone"+recalled)
	h.disk("", 50)
	h.round(time.Minute)
	h.wantSent("its end", "phone"+overWarn)
}

const (
	phoneBroken = `warning The webhook "phone" does not get the Alerts: it answers HTTP 403. Once it is repaired, send it a test.`
	chatBroken  = `warning The webhook "chat" does not get the Alerts: it answers HTTP 403. Once it is repaired, send it a test.`
	diskWarned  = "warning " + dataDisk + " is 91 % full."
)

func TestABrokenDestinationIsToldToTheOthers(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone", "chat")
	h.sentTo(nil, []string{"phone", "chat"})
	h.refuses("phone")
	h.disk("", 91)
	h.round(time.Minute)
	for _, after := range tries {
		h.wantAlerts("within the hour", diskWarned)
		h.round(after * time.Minute)
	}
	h.receiver.messages()
	h.round(10 * time.Second)
	h.wantAlerts("after an hour", phoneBroken, diskWarned)
	if got := h.openAlerts()[0]["link"]; got != "/webhooks" {
		t.Errorf("it leads to %v", got)
	}
	h.round(time.Minute)
	h.wantSent("the other is told, and not itself", "chat opened: warning Sending fails, phone it answers HTTP 403")
	h.restartMarineris()
	h.during(time.Hour)
	h.wantAlerts("after a restart", phoneBroken, diskWarned)

	// A test that fails changes nothing; one that gets through closes it.
	mustDo(t, h.admin, "POST", h.webhook("phone", "/test"), nil)
	h.round(10 * time.Second)
	h.wantAlerts("a test that fails", phoneBroken, diskWarned)
	h.refuses()
	mustDo(t, h.admin, "POST", h.webhook("phone", "/test"), nil)
	h.receiver.messages()
	h.round(10 * time.Second)
	h.wantAlerts("a test that works", diskWarned)
	h.round(time.Minute)
	h.wantSent("its end", "chat resolved: warning Sending fails, phone")
	wantHistory(t, h.admin, "closed", "warning Sending fails: phone, ended  /webhooks")
}

func TestAMessageThatGetsThroughEndsTheWarning(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone")
	h.sentTo(nil, []string{"phone"})
	h.refuses("phone")
	h.disk("", 91)
	h.during(90 * time.Minute)
	h.wantAlerts("broken", phoneBroken, diskWarned)
	h.refuses()
	h.disk("", 50)
	h.disk("", 91)
	h.receiver.messages()
	h.round(time.Minute)
	h.wantSent("another Alert", "phone"+warned)
	h.round(10 * time.Second)
	h.wantAlerts("it got through", diskWarned)
}

func TestTheWarningEndsOnceNothingUsesTheDestination(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(*hooked){
		"not chosen any more": func(h *hooked) { h.sentTo(nil, []string{"chat"}) },
		"deleted":             func(h *hooked) { mustDo(h.t, h.admin, "DELETE", h.webhook("phone", ""), nil) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHooked(t, "phone", "chat")
			h.sentTo(nil, []string{"phone", "chat"})
			h.refuses("phone")
			h.disk("", 91)
			h.during(90 * time.Minute)
			h.wantAlerts("broken", phoneBroken, diskWarned)
			leave(h)
			h.round(10 * time.Second)
			h.wantAlerts("left", diskWarned)
			wantHistory(t, h.admin, "under its name", "warning Sending fails: phone, ended  /webhooks")
			if name == "deleted" {
				return
			}
			h.sentTo(nil, []string{"phone", "chat"})
			h.round(10 * time.Second)
			h.wantAlerts("chosen again: nothing failed yet", diskWarned)
		})
	}
}

func TestTwoBrokenDestinationsDoNotAnswerEachOtherForEver(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone", "chat")
	h.sentTo(nil, []string{"phone", "chat"})
	h.refuses("phone", "chat")
	h.disk("", 91)
	h.during(4 * time.Hour)
	h.wantAlerts("one each", phoneBroken, chatBroken, diskWarned)
	h.receiver.messages()
	h.during(3 * time.Hour) // a warning takes an hour of failures: time for two more
	h.wantSent("silence")
	h.wantAlerts("the same", phoneBroken, chatBroken, diskWarned)
}

func TestABrokenEmailIsToldToTheWebhooks(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	h := &hooked{m.measured, map[string]string{}}
	h.add("phone")
	h.sentTo(nil, []string{"email", "phone"})
	h.saveEmail(h.admin, map[string]any{"password": "wrong-One"})
	h.disk("", 91)
	h.during(90 * time.Minute)
	h.wantAlerts("broken", "warning The Alerts do not go out by e-mail: the SMTP server answers 535. Once it is repaired, send a test e-mail.", diskWarned)
	h.wantSent("told", "phone"+warned, "phone opened: warning Sending fails, E-mail the SMTP server answers 535")
	h.saveEmail(h.admin, nil)
	mustDo(t, h.admin, "POST", serverEmailPath+"/test", nil)
	h.round(10 * time.Second)
	h.wantAlerts("a test works", diskWarned)

	// Without a Server e-mail nothing fails: the settings say why nothing is sent.
	mustDo(t, h.admin, "DELETE", serverEmailPath, nil)
	h.disk("", 96)
	h.during(2 * time.Hour)
	h.wantAlerts("without a Server e-mail", "critical "+dataDisk+" is 96 % full.")
}

func TestTheWarningCanBeTurnedOff(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone")
	h.sentTo(nil, []string{"phone"})
	h.refuses("phone")
	h.disk("", 91)
	h.during(90 * time.Minute)
	h.choose(only(alertSendingFails, false))
	h.round(10 * time.Second)
	h.wantAlerts("off", diskWarned)
}

func TestASlowDestinationDelaysNeitherTheOthersNorTheWatch(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "slow", "phone")
	h.sentTo([]string{"slow", "phone"}, []string{"slow", "phone"})
	answers := make(chan struct{})
	h.receiver.answers(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-answers
		}
	})
	h.hurried = true
	h.disk("", 91)
	h.round(time.Minute)
	h.disk("", 96)
	h.wantAlerts("the watch goes on", "critical "+dataDisk+" is 96 % full.")
	deadline := time.Now().Add(4 * time.Second)
	for phone := 0; phone < 2; {
		for _, r := range h.receiver.messages() {
			if r.URI == "/phone" {
				phone++
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the other got %d messages while one is slow", phone)
		}
		h.round(10 * time.Second)
		time.Sleep(5 * time.Millisecond)
	}
	close(answers)
	h.srv.sending.Wait()
}

func TestAWebhookThatFailsGivesNothingAway(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "chat")
	h.ids["phone"] = fmt.Sprintf("webhook:%v", addWebhook(t, h.admin, "phone", webhookAddress, webhookToken)["id"])
	h.sentTo(nil, []string{"phone", "chat"})
	h.receiver.answers(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat" {
			http.Error(w, "refused: s3cret-Answer", http.StatusForbidden)
		}
	})
	h.disk("", 91)
	h.during(90 * time.Minute)
	h.wantAlerts("broken", phoneBroken, diskWarned)
	all := h.log.String() + string(mustDo(t, h.admin, "GET", "/api/alerts", nil).Raw)
	for _, r := range h.receiver.messages() {
		all += r.Body
	}
	if !strings.Contains(all, "Sending fails") || !strings.Contains(h.log.String(), "it answers HTTP 403") {
		t.Errorf("nothing about it: %s", all)
	}
	for _, private := range []string{"s3cret", receiverHost} {
		if strings.Contains(all, private) {
			t.Errorf("%q is told", private)
		}
	}
}
