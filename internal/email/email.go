// Package email sends messages through the Server e-mail, the one SMTP
// account of the server. Connections are always encrypted: implicit TLS, or
// STARTTLS that the server must offer.
package email

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/photonring/marineris-server/internal/secrets"
	"github.com/photonring/marineris-server/internal/store"
)

// sealContext is the encryption context of the SMTP password.
const sealContext = "server-email:password"

// SealPassword encrypts the SMTP password for the store.
func SealPassword(box *secrets.Box, password string) (string, error) {
	return box.Seal([]byte(password), sealContext)
}

// Password decrypts the SMTP password of the Server e-mail.
func Password(box *secrets.Box, e store.ServerEmail) (string, error) {
	b, err := box.Open(e.Password, sealContext)
	return string(b), err
}

// Sender sends messages. The zero value is ready to use.
type Sender struct {
	// Roots verify the SMTP server's certificate (nil: the system's).
	Roots *x509.CertPool
	// Dial opens connections (nil: the network).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Timeout bounds the whole exchange (0: 10 seconds).
	Timeout time.Duration
}

// Refusal is an error that the SMTP server answered with.
type Refusal struct {
	// Code is the SMTP code: the one part that names nobody.
	Code int
	text string
}

func (r *Refusal) Error() string { return r.text }

// Send sends a plain-text message through the account e, signing in with
// password. Its errors carry what the SMTP server answered (a Refusal), without
// the password.
func (s *Sender) Send(ctx context.Context, e store.ServerEmail, password, to, subject, body string) error {
	err := s.send(ctx, e, password, to, subject, body)
	if err == nil {
		return nil
	}
	// As the server wrote it: Error() quotes the text, which would hide a
	// password holding a quote or an accent from scrub.
	var answer *textproto.Error
	if errors.As(err, &answer) {
		return &Refusal{answer.Code, scrub(fmt.Sprintf("%d %s", answer.Code, answer.Msg), e.Username, password)}
	}
	return errors.New(scrub(err.Error(), e.Username, password))
}

func (s *Sender) send(ctx context.Context, e store.ServerEmail, password, to, subject, body string) error {
	from, err := mail.ParseAddress(e.Sender)
	if err != nil {
		return err
	}
	msg, err := message(from, to, subject, body)
	if err != nil {
		return err
	}
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dial := s.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	conn, err := dial(ctx, "tcp", net.JoinHostPort(e.Host, strconv.Itoa(e.Port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}

	// A caller that gives up does not wait for the server.
	raw := conn
	defer context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })()

	conf := &tls.Config{ServerName: e.Host, MinVersion: tls.VersionTLS12, RootCAs: s.Roots}
	if e.Security == store.EmailTLS {
		conn = tls.Client(conn, conf)
	}
	c, err := smtp.NewClient(conn, e.Host)
	if err != nil {
		return err
	}
	if e.Security != store.EmailTLS {
		if offered, _ := c.Extension("STARTTLS"); !offered {
			return errors.New("the server does not offer STARTTLS on this port")
		}
		if err := c.StartTLS(conf); err != nil {
			return err
		}
	}
	auth, err := chooseAuth(c, e, password)
	if err != nil {
		return err
	}
	if err := c.Auth(auth); err != nil {
		return err
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	_ = c.Quit() // the message is already accepted
	return nil
}

// chooseAuth picks the sign-in method in Authelia's order of preference, so
// that a test e-mail tells whether Authelia can sign in too.
func chooseAuth(c *smtp.Client, e store.ServerEmail, password string) (smtp.Auth, error) {
	_, params := c.Extension("AUTH")
	offered := strings.Fields(strings.ToUpper(params))
	switch {
	case slices.Contains(offered, "CRAM-MD5"):
		return smtp.CRAMMD5Auth(e.Username, password), nil
	case slices.Contains(offered, "PLAIN"):
		return smtp.PlainAuth("", e.Username, password, e.Host), nil
	case slices.Contains(offered, "LOGIN"):
		return &loginAuth{answers: []string{e.Username, password}}, nil
	}
	return nil, fmt.Errorf("the server offers no supported sign-in method (it offers: %s)", strings.Join(offered, ", "))
}

// loginAuth is the LOGIN method, which net/smtp lacks: the server asks for
// the username, then for the password.
type loginAuth struct{ answers []string }

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if len(a.answers) == 0 {
		return nil, errors.New("unexpected question from the server")
	}
	answer := a.answers[0]
	a.answers = a.answers[1:]
	return []byte(answer), nil
}

func message(from *mail.Address, to, subject, body string) ([]byte, error) {
	// Names and subjects get encoded below; the domain of an address does not.
	if strings.ContainsAny(from.Address+to, "\r\n") {
		return nil, errors.New("an address holds a line break")
	}
	_, domain, _ := strings.Cut(from.Address, "@")
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", from.String()},
		{"To", (&mail.Address{Address: to}).String()},
		// One encoded word per line: a line holds 998 characters at most.
		{"Subject", strings.ReplaceAll(mime.QEncoding.Encode("utf-8", subject), "?= =?", "?=\r\n =?")},
		{"Date", time.Now().Format(time.RFC1123Z)},
		{"Message-ID", "<" + secrets.HexToken(16) + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	w := quotedprintable.NewWriter(&b)
	if _, err := w.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n"))); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// maxError bounds what is shown of an SMTP server's answer.
const maxError = 500

// scrub removes the password, in every form it is sent in, from an error.
func scrub(msg, username, password string) string {
	msg = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, msg)
	if password != "" {
		b64 := base64.StdEncoding.EncodeToString
		for _, v := range []string{b64([]byte("\x00" + username + "\x00" + password)), b64([]byte(password)), password} {
			msg = strings.ReplaceAll(msg, v, "••••")
		}
	}
	if r := []rune(msg); len(r) > maxError {
		msg = string(r[:maxError]) + "…"
	}
	return msg
}
