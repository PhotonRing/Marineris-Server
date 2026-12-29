package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// mailed is a server with a Server e-mail, whose rounds the test gives.
type mailed struct {
	*measured
	smtp *smtpServer
	// read is how many e-mails mails has given.
	read int
}

func newMailed(t *testing.T, setUp func(*smtpServer)) *mailed {
	t.Helper()
	m := &mailed{measured: newMeasured(t)}
	m.smtp = newSMTPServer(t, func(s *smtpServer) {
		s.implicit = true
		if setUp != nil {
			setUp(s)
		}
	})
	m.srv.Email.Dial, m.srv.Email.Roots = m.smtp.dial, m.smtp.roots
	m.saveEmail(m.admin, nil)
	return m
}

// has gives a User an address of their own.
func (e *env) has(name, address string) {
	e.t.Helper()
	if err := e.store.UpdateUserProfile(e.t.Context(), e.userID(name), name, address); err != nil {
		e.t.Fatal(err)
	}
}

type arrivedMail struct{ to, subject, body string }

// mails are the e-mails that arrived since the last call, by recipient.
func (m *mailed) mails() []arrivedMail {
	m.t.Helper()
	all := m.smtp.received()
	var out []arrivedMail
	for _, raw := range all[m.read:] {
		to, text, _ := strings.Cut(raw, "\n")
		msg, err := mail.ReadMessage(strings.NewReader(text))
		if err != nil {
			m.t.Fatal(err)
		}
		subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
		if err != nil {
			m.t.Fatal(err)
		}
		body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
		if err != nil || msg.Header.Get("To") != "<"+to+">" {
			m.t.Fatalf("%v, To %q for %s", err, msg.Header.Get("To"), to)
		}
		out = append(out, arrivedMail{to, subject, strings.ReplaceAll(string(body), "\r\n", "\n")})
	}
	m.read = len(all)
	slices.SortStableFunc(out, func(a, b arrivedMail) int { return strings.Compare(a.to, b.to) })
	return out
}

// wantMails compares the e-mails since the last call, each as "to: subject".
func (m *mailed) wantMails(what string, want ...string) []arrivedMail {
	m.t.Helper()
	got := m.mails()
	var said []string
	for _, g := range got {
		said = append(said, g.to+": "+g.subject)
	}
	if !slices.Equal(said, want) {
		m.t.Fatalf("%s: %q, want %q", what, said, want)
	}
	return got
}

const (
	mailWarning  = "ops@example.com: Warning on Marineris: Disk nearly full"
	mailCritical = "ops@example.com: Critical on Marineris: Disk nearly full"
	mailResolved = "ops@example.com: Resolved on Marineris: Disk nearly full"
)

func TestAnAlertGoesOutByEmailThenItsEnd(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	if _, err := m.store.UpdateSettings(t.Context(), func(st *store.Settings) error {
		st.UpdateCheckZone = "Europe/Paris"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m.disk("", 91) // 10:00:10 UTC
	m.disk("", 92)
	m.round(40 * time.Second)
	m.wantMails("50 seconds later")
	m.round(10 * time.Second)
	want := "Warning: Disk nearly full\nMarineris's data: 92 %\nSince 24 Dec 2026, 11:00 (Europe/Paris)\n\n" +
		"Open the Alerts: https://" + uiHost + "/alerts\n\n" +
		"Sent by Marineris to its Administrators. Each of them can turn these e-mails off in their Account.\n"
	if got := m.wantMails("a minute later", mailWarning)[0].body; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	m.round(time.Hour)
	m.wantMails("nothing new")

	m.disk("", 96)
	m.round(time.Minute)
	m.wantMails("it rose", mailCritical)
	m.disk("", 91)
	m.round(time.Minute)
	m.wantMails("it went down")
	m.disk("", 50)
	m.round(time.Minute)
	over := m.wantMails("it closed", mailResolved)[0].body
	if !strings.HasPrefix(over, "Resolved: Disk nearly full\nMarineris's data\nFrom 24 Dec 2026, 11:00 to 24 Dec 2026, 12:0") {
		t.Errorf("the end: %q", over)
	}
	m.round(time.Hour)
	m.wantMails("all is said")
}

func TestWhatHappensWithinAMinuteIsOneMessage(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	m.disks(map[string]string{"films": "8:17", "music": "8:33"})
	m.disk("films", 91)
	m.disk("music", 96)
	m.disk("films", 97)
	m.disk("", 91)
	m.disk("", 50) // over before it was told
	m.round(30 * time.Second)
	got := m.wantMails("one message", "ops@example.com: 3 Alerts on Marineris, 2 critical")[0].body
	var said []string
	for part := range strings.SplitSeq(got, "\n\n") {
		if lines := strings.Split(part, "\n"); len(lines) == 3 {
			said = append(said, lines[0]+", "+lines[1])
		}
	}
	if want := []string{"Critical: Disk nearly full, films: 97 %", "Critical: Disk nearly full, music: 96 %", "Resolved: Disk nearly full, Marineris's data"}; !slices.Equal(said, want) {
		t.Errorf("%q, want %q", said, want)
	}
	m.disk("films", 50)
	m.round(50 * time.Second)
	m.wantMails("a minute after the last one, but not since it closed")
	m.round(10 * time.Second)
	m.wantMails("then", mailResolved)
}

func TestNothingIsSentAboutAMutedAlert(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	set := func(action string) {
		t.Helper()
		mustDo(t, m.admin, "POST", "/api/alerts/"+m.openAlerts()[0]["id"].(string)+"/"+action, nil)
	}
	m.disk("", 91)
	set("mute")
	m.round(time.Hour)
	m.disk("", 96)
	m.round(time.Hour)
	m.disk("", 50)
	m.round(time.Hour)
	m.wantMails("muted before it was sent")

	m.disk("", 91)
	m.round(time.Minute)
	m.wantMails("the next one", mailWarning)
	set("mute")
	m.disk("", 50)
	m.round(time.Hour)
	m.wantMails("muted after it was sent")

	m.disk("", 91)
	set("mute")
	m.round(time.Hour)
	set("unmute")
	m.round(10 * time.Second)
	m.wantMails("unmuted", mailWarning)
}

func TestNothingIsSentWhenTheSettingsCloseAnAlert(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	m.disk("", 91)
	m.choose(only(alertDiskFull, false))
	m.round(time.Hour)
	m.wantMails("turned off before it was sent")
	m.choose(only(alertDiskFull, true))
	m.round(10 * time.Second)
	m.round(time.Minute)
	m.wantMails("turned on", mailWarning)
	m.choose(only(alertDiskFull, false))
	m.round(time.Hour)
	m.wantMails("turned off after")

	m.runs(job("running"))
	m.round(10 * time.Second)
	m.ends("oom")
	m.during(4 * time.Minute)
	if got := m.wantMails("a service stopped", "ops@example.com: Critical on Marineris: Service stopped")[0].body; !strings.Contains(got, "\njob: exit code 137, out of memory\n") {
		t.Errorf("%q", got)
	}
	m.choose(leftOut("job"))
	m.round(time.Hour)
	m.wantMails("the service is left out")
}

func TestAMistakeBeingCorrectedIsNotSent(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	db := m.openDB()
	if _, err := db.Exec(`INSERT INTO dns_profiles(name, provider, config, created_at, updated_at, last_test_at, last_test_msg)
		VALUES ('Home', 'ovh', '', ?1, ?1, ?1, 'refused')`, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	works := func(ok bool) {
		t.Helper()
		if _, err := db.Exec(`UPDATE dns_profiles SET last_test_ok = ?`, ok); err != nil {
			t.Fatal(err)
		}
		m.round(10 * time.Second)
	}
	m.round(10 * time.Second)
	m.round(100 * time.Second)
	m.wantMails("before 2 minutes")
	works(true)
	m.round(time.Hour)
	m.wantMails("corrected before")

	works(false)
	m.round(time.Minute)
	m.disk("", 91)
	m.round(40 * time.Second)
	m.wantMails("still nothing")
	m.round(10 * time.Second)
	m.wantMails("both, once it is 2 minutes old", "ops@example.com: 2 Alerts on Marineris")
	works(true)
	m.round(time.Minute)
	m.wantMails("its end", "ops@example.com: Resolved on Marineris: DNS profile test failed")
}

func TestWhoGetsTheAlertsByEmail(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	bob, eve := m.admins("bob"), m.admins("eve")
	m.addUser("lea")
	m.has("lea", "lea@example.com")
	// settings is what they say: the problem, how many recipients, whether it is the
	// address of the certificates.
	sent := func(what, settings string, want ...string) {
		t.Helper()
		e := alertSettingsOf(t, m.admin).Email
		if got := fmt.Sprintf("%s %d %v", e.Problem, e.Recipients, e.ToCertificates); got != settings {
			t.Errorf("%s: the settings say %q, want %q", what, got, settings)
		}
		m.disk("", 91)
		m.round(time.Minute)
		var got []string
		for _, one := range m.mails() {
			got = append(got, one.to)
			if strings.Contains(one.body, "@") {
				t.Errorf("%s: an address in the message: %q", what, one.body)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
		m.disk("", 50)
		m.round(time.Minute)
		m.mails()
	}
	wantIt := func(c *client, on bool) {
		t.Helper()
		mustDo(t, c, "PUT", "/api/account/alert-emails", map[string]bool{"on": on})
		if got := mustDo(t, c, "GET", "/api/auth/session", nil).Body["alert_emails"]; got != on {
			t.Errorf("the session says %v", got)
		}
	}

	m.has(testUser, "")
	sent("nobody has an address", " 1 true", "ops@example.com")
	m.has("bob", "bob@example.com")
	m.has("eve", "eve@example.com")
	sent("two have one", " 2 false", "bob@example.com", "eve@example.com")
	wantIt(bob, false)
	sent("one opted out", " 1 false", "eve@example.com")
	wantIt(eve, false)
	sent("both did", "all_opted_out 0 false")
	wantIt(bob, true)
	if err := m.store.SetUserDisabled(t.Context(), m.userID("bob"), true); err != nil {
		t.Fatal(err)
	}
	sent("the other is disabled", "all_opted_out 0 false")
	if got := m.audited("account.", "%s %s %s %v %s"); !slices.Equal(got, []string{
		"bob account.alert_emails bob true on", "eve account.alert_emails eve true off", "bob account.alert_emails bob true off",
	}) {
		t.Errorf("audit log: %q", got)
	}
}

func TestTheEmailChoiceIsForAdministrators(t *testing.T) {
	t.Parallel()
	e, admin := appliedEnv(t)
	e.setAutheliaProtection(true)
	e.addUser("lea")
	lea := e.signedIn("lea")
	if r := lea.do("PUT", "/api/account/alert-emails", map[string]bool{"on": false}); r.Status != http.StatusForbidden {
		t.Errorf("a User: %d %s", r.Status, r.Raw)
	}
	if _, told := mustDo(t, lea, "GET", "/api/auth/session", nil).Body["alert_emails"]; told {
		t.Error("the session of a User has the choice")
	}
	if got := mustDo(t, admin, "GET", "/api/auth/session", nil).Body["alert_emails"]; got != true {
		t.Errorf("at first: %v", got)
	}
	if r := admin.do("PUT", "/api/account/alert-emails", map[string]any{}); r.Status != http.StatusBadRequest {
		t.Errorf("without the choice: %d %s", r.Status, r.Raw)
	}
}

func TestTheDestinationsOfEachLevel(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	v := alertSettingsOf(t, m.admin)
	if !slices.Equal(v.CriticalTo, []string{"email"}) || !slices.Equal(v.WarningTo, []string{"email"}) || fmt.Sprint(v.Destinations) != "[{email E-mail}]" {
		t.Errorf("at first: %+v", v)
	}
	m.choose(map[string]any{"warning_to": []string{}})
	if v := alertSettingsOf(t, m.admin); len(v.WarningTo) != 0 || v.WarningTo == nil || len(v.CriticalTo) != 1 {
		t.Errorf("saved: %+v", v)
	}
	m.disk("", 91)
	m.round(time.Hour)
	m.wantMails("a warning")
	m.disk("", 96)
	m.round(time.Minute)
	m.wantMails("it rises", mailCritical)
	m.disk("", 91)
	m.disk("", 50)
	m.round(time.Minute)
	m.wantMails("its end, where it was sent", mailResolved)

	m.disk("", 96)
	m.round(time.Minute)
	m.wantMails("another", mailCritical)
	m.choose(map[string]any{"critical_to": []string{}})
	m.disk("", 50)
	m.round(time.Hour)
	m.wantMails("nothing is sent any more")

	if r := m.admin.do("PUT", alertSettingsPath, map[string]any{"critical_to": []string{"pigeon"}}); r.Status != http.StatusBadRequest || !strings.Contains(string(r.Raw), `"field":"critical_to"`) {
		t.Errorf("one that is not offered: %d %s", r.Status, r.Raw)
	}
	if got := m.audited("alert.settings", "%[5]s"); !slices.Equal(got, []string{"critical Alerts sent to: E-mail → web interface only", "warnings sent to: E-mail → web interface only"}) {
		t.Errorf("audit log: %q", got)
	}
}

func TestTheSettingsSayWhetherEmailCanGoOut(t *testing.T) {
	t.Parallel()
	m := newMeasured(t)
	email := func() alertEmailView { t.Helper(); return alertSettingsOf(t, m.admin).Email }
	if e := email(); e.Problem != "no_server_email" || e.LastSuccessAt != nil {
		t.Errorf("without a Server e-mail: %+v", e)
	}
	// What happened before there was one is not sent afterwards.
	m.disk("", 91)
	m.round(time.Hour)
	srv := newSMTPServer(t, func(s *smtpServer) { s.implicit = true })
	m.srv.Email.Dial, m.srv.Email.Roots = srv.dial, srv.roots
	m.saveEmail(m.admin, nil)
	m.round(time.Hour)
	if e := email(); e.Problem != "" || e.LastSuccessAt != nil || len(srv.received()) != 0 {
		t.Errorf("with one: %+v, sent %q", e, srv.received())
	}
	m.disk("", 96)
	m.round(time.Minute)
	first := email().LastSuccessAt
	if len(srv.received()) != 1 || first == nil {
		t.Fatalf("sent: %d, last success %v", len(srv.received()), first)
	}
	// The test of another account says nothing of this one.
	mustDo(t, m.admin, "POST", serverEmailPath+"/test", serverEmail(map[string]any{"sender": "other@example.com"}))
	if got := email().LastSuccessAt; got == nil || !got.Equal(*first) {
		t.Errorf("after the test of another account: %v", got)
	}
	m.saveEmail(m.admin, map[string]any{"sender": "other@example.com"})
	if got := email().LastSuccessAt; got != nil {
		t.Errorf("another account: %v", got)
	}
	mustDo(t, m.admin, "POST", serverEmailPath+"/test", nil)
	if email().LastSuccessAt == nil {
		t.Error("the test of the saved account is not a success")
	}
}

func TestASlowSMTPServerDoesNotHoldUpTheWatch(t *testing.T) {
	t.Parallel()
	m := newMailed(t, func(s *smtpServer) { s.silent = true })
	m.srv.Email.Timeout = 3 * time.Second
	m.hurried = true
	m.disk("", 91)
	began := time.Now()
	m.round(time.Minute)
	m.disk("", 96)
	m.wantAlerts("meanwhile", "critical "+dataDisk+" is 96 % full.")
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the rounds took %s", took)
	}
	m.srv.sending.Wait()
	var line string
	for l := range strings.Lines(m.log.String()) {
		if strings.Contains(l, "e-mail about the Alerts") {
			line += l
		}
	}
	if !strings.Contains(line, "no answer") || strings.Contains(line, "@") || strings.Contains(line, "127.0.0.1") || strings.Contains(line, smtpHost) {
		t.Errorf("the log: %q", line)
	}
}

func TestARefusedEmailIsTriedAgain(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	m.saveEmail(m.admin, map[string]any{"password": "wrong-One"})
	m.disk("", 91)
	m.round(time.Minute)
	m.round(time.Minute)
	if got := strings.Count(m.log.String(), "the SMTP server answers 535"); got != 2 || strings.Contains(m.log.String(), "wrong-One") {
		t.Errorf("tried %d times: %s", got, m.log.String())
	}
	if alertSettingsOf(t, m.admin).Email.LastSuccessAt != nil {
		t.Error("a success")
	}
	m.saveEmail(m.admin, nil)
	m.round(2 * time.Minute)
	m.wantMails("once the password is right", mailWarning)
}

func TestWhatWaitsSurvivesARestart(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	m.disk("", 91)
	m.restartMarineris()
	m.disk("", 93)
	m.round(50 * time.Second)
	if got := m.wantMails("after a restart", mailWarning)[0].body; !strings.Contains(got, "93 %") {
		t.Errorf("not the figures of the moment: %q", got)
	}
	m.restartMarineris()
	m.round(time.Hour)
	m.wantMails("not twice")
	m.disk("", 50)
	m.restartMarineris()
	m.round(time.Minute)
	m.wantMails("its end", mailResolved)
}

func TestAMessageCutShortIsSentAfterTheRestart(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	m.disk("", 91)
	m.srv.sendingGrace = 10 * time.Millisecond
	m.srv.Email.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	m.hurried = true
	m.round(time.Minute)
	m.srv.Stop()
	m.hurried = false
	m.srv.Email.Dial = m.smtp.dial
	m.restartMarineris()
	m.round(2 * time.Minute)
	m.wantMails("after the restart", mailWarning)
}

// The receiver answers while Marineris stops: it has the message, once.
func TestAMessageOnItsWayArrivesBeforeMarinerisStops(t *testing.T) {
	t.Parallel()
	h := newHooked(t, "phone")
	h.sentTo(nil, []string{"phone"})
	h.disk("", 91)
	arrived, answer := make(chan struct{}), make(chan struct{})
	h.receiver.answers(func(w http.ResponseWriter, _ *http.Request) {
		close(arrived)
		<-answer
		w.WriteHeader(http.StatusNoContent)
	})
	h.at = h.at.Add(time.Minute)
	round, over := context.WithCancel(t.Context())
	h.srv.Measurements.Round(round, h.at)
	<-arrived
	over()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		h.srv.Stop()
	}()
	select {
	case <-stopped:
		t.Error("Marineris does not wait for the message")
	case <-time.After(100 * time.Millisecond):
	}
	close(answer)
	<-stopped
	h.receiver.answers(nil)
	h.restartMarineris()
	h.round(2 * time.Minute)
	h.wantSent("once", "phone"+warned)
	h.disk("", 50)
	h.round(time.Minute)
	h.wantSent("its end, since it was told", "phone"+overWarn)
}

func TestTheAlertsAreSentWithoutTheDatabase(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	db := m.openDB()
	for _, table := range []string{"alerts", "alert_news"} {
		if _, err := db.Exec(`CREATE TRIGGER full_` + table + ` BEFORE INSERT ON ` + table + ` BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`); err != nil {
			t.Fatal(err)
		}
	}
	m.disk("", 96)
	m.round(time.Minute)
	m.wantMails("it opened", mailCritical)
	m.round(time.Hour)
	m.disk("", 50)
	m.round(time.Minute)
	m.wantMails("it closed", mailResolved)
}

// Each private text of this test is on the server, in what an Alert is about.
func TestAMessageHoldsNothingPrivate(t *testing.T) {
	t.Parallel()
	m := newMailed(t, nil)
	bob := m.admins("bob")
	m.disk("", 96)
	alert := "/api/alerts/" + m.openAlerts()[0]["id"].(string)
	mustDo(t, bob, "POST", alert+"/mute", nil)
	mustDo(t, bob, "POST", alert+"/unmute", nil)
	for _, component := range []string{"caddy", "authelia"} {
		if err := m.store.AddConfigVersion(t.Context(), &store.ConfigVersion{Component: component, Actor: "bob", Reason: "by bob", Status: store.ConfigFailed, Error: "s3cr3t error at 192.0.2.7"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.openDB().Exec(`INSERT INTO dns_profiles(name, provider, config, created_at, updated_at, last_test_at, last_test_msg)
		VALUES ('Home', 'ovh', '', ?1, ?1, ?1, 'the key s3cr3t is refused from 192.0.2.7')`, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	m.caddy.mu.Lock()
	m.caddy.down = errors.New("dial tcp 172.18.0.3:2019: s3cr3t")
	m.caddy.mu.Unlock()
	m.runs(job("running"))
	m.round(10 * time.Second)
	m.ends("crash")
	m.during(5 * time.Minute)
	var all string
	for _, one := range m.mails() {
		all += one.subject + "\n" + one.body
	}
	for _, title := range []string{"Disk nearly full", "Configuration change failed", "DNS profile test failed", "Component down", "Service stopped"} {
		if !strings.Contains(all, title) {
			t.Errorf("nothing about %q: %s", title, all)
		}
	}
	for _, private := range []string{"s3cr3t", "bob", testUser, "192.0.2.7", "172.18.", "127.0.0.1", "dial tcp", "log line", "refused", "@", smtpHost} {
		if strings.Contains(all, private) {
			t.Errorf("a message holds %q: %s", private, all)
		}
	}
}
