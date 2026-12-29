package email

import (
	"mime"
	"net/mail"
	"slices"
	"strings"
	"testing"
)

// Nothing a person can set may add a header (a hidden recipient, say) to an
// e-mail, or end its headers early.
func TestMessageHeadersCannotBeAdded(t *testing.T) {
	const inject = "x\r\nBcc: mallory@example.com\r\n\r\nhello"
	want := []string{"Content-Transfer-Encoding", "Content-Type", "Date", "From", "Message-Id", "Mime-Version", "Subject", "To"}
	for name, tc := range map[string]struct{ sender, subject, body string }{
		"sender's name": {sender: inject},
		"subject":       {subject: inject},
		"body":          {body: inject},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := message(&mail.Address{Name: tc.sender, Address: "hub@example.com"}, "ada@example.com", tc.subject, tc.body)
			if err != nil {
				t.Fatal(err)
			}
			m, err := mail.ReadMessage(strings.NewReader(string(raw)))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for h := range m.Header {
				got = append(got, h)
			}
			slices.Sort(got)
			if !slices.Equal(got, want) || m.Header.Get("To") != "<ada@example.com>" {
				t.Fatalf("headers %v, To %q", got, m.Header.Get("To"))
			}
		})
	}
	for name, a := range map[string][2]string{
		"sender":    {"hub@example.com\r\nBcc:mallory", "ada@example.com"},
		"recipient": {"hub@example.com", "ada@example.com\nBcc:mallory"},
	} {
		if _, err := message(&mail.Address{Address: a[0]}, a[1], "s", "b"); err == nil {
			t.Errorf("a line break in the %s's address was accepted", name)
		}
	}
}

// A line of an e-mail holds 998 characters at most, whatever the subject.
func TestALongSubjectIsFolded(t *testing.T) {
	subject := strings.Repeat("警報🚀", 40)
	raw, err := message(&mail.Address{Address: "hub@example.com"}, "ada@example.com", subject, "b")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(raw), "\r\n") {
		if len(line) > 200 {
			t.Errorf("a line of %d characters", len(line))
		}
	}
	m, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject")); err != nil || got != subject {
		t.Errorf("read back: %q, %v", got, err)
	}
}
