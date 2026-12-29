package webhooks

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/photonring/marineris-server/internal/message"
)

// The apps, and what each of them takes at most.
const (
	// ntfy makes an attachment of a longer message, and refuses JSON of more
	// than twice that.
	// https://docs.ntfy.sh/publish/#limitations, server/server.go (transformBodyJSON)
	ntfyMessageBytes = 4096
	ntfyBodyBytes    = 2 * ntfyMessageBytes
	// Gotify documents no limit and takes 10 MB, but keeps the message in a
	// column that holds this much on MySQL (model/message.go).
	gotifyMessageBytes = 65535
	// https://docs.discord.com/developers/resources/message#embed-object-embed-limits
	discordDescriptionChars = 4096
)

// tone is what sets the priority or the colour of a whole message: the most
// serious of what is open in it.
type tone int

const (
	toneTest tone = iota
	toneResolved
	toneWarning
	toneCritical
)

func toneOf(m message.Message) tone {
	t := toneTest
	for _, a := range m.Alerts {
		switch {
		case a.Event == message.Resolved:
			t = max(t, toneResolved)
		case a.Level == message.Critical:
			t = max(t, toneCritical)
		default:
			t = max(t, toneWarning)
		}
	}
	return t
}

// A test has the priority of a warning.
var (
	ntfyPriorities   = map[tone]int{toneCritical: 5, toneWarning: 3, toneResolved: 3, toneTest: 3}
	gotifyPriorities = map[tone]int{toneCritical: 8, toneWarning: 5, toneResolved: 2, toneTest: 5}
	discordColours   = map[tone]int{toneCritical: 0xD32F2F, toneWarning: 0xF59E0B, toneResolved: 0x2E9E5B, toneTest: 0x3B82F6}
)

// joined is the text of a message: as many of its Alerts as fit, whole, then
// how many are left out. One Alert fits in every format.
func joined(m message.Message, fits func(string) bool) string {
	texts := m.Texts()
	first := func(n int) string {
		s := strings.Join(texts[:n], "\n\n")
		if n < len(texts) {
			s += fmt.Sprintf("\n\nand %d more", len(texts)-n)
		}
		return s
	}
	if all := first(len(texts)); fits(all) {
		return all
	}
	n := 1
	for n+1 < len(texts) && fits(first(n+1)) {
		n++
	}
	return first(n)
}

type ntfyBody struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Priority int    `json:"priority"`
	Click    string `json:"click,omitempty"`
}

// ntfy takes JSON at the root of the server only, with the topic in it. The
// message is plain text there unless told otherwise.
func ntfy(t Target, m message.Message) (request, error) {
	root, topic, err := ntfyTopic(t.Address)
	if err != nil {
		return request{}, err
	}
	b := ntfyBody{Topic: topic, Title: m.Title(), Priority: ntfyPriorities[toneOf(m)], Click: m.Link}
	b.Message = joined(m, func(s string) bool {
		whole := b
		whole.Message = s
		body, err := encode(whole)
		return err == nil && len(s) <= ntfyMessageBytes && len(body) <= ntfyBodyBytes
	})
	body, err := encode(b)
	return request{address: root, header: bearer(t.Token), body: body}, err
}

var ntfyTopicRE = regexp.MustCompile(`^/([-_A-Za-z0-9]{1,64})$`)

// ntfyTopic splits the address of a topic. The name of a topic can be all it
// takes to read it: the error does not repeat it.
func ntfyTopic(address string) (root, topic string, err error) {
	u, err := url.Parse(address)
	if err == nil && u.RawQuery == "" && !u.ForceQuery {
		if found := ntfyTopicRE.FindStringSubmatch(u.Path); found != nil {
			return u.Scheme + "://" + u.Host + "/", found[1], nil
		}
	}
	return "", "", errors.New("must be that of a topic, like https://ntfy.sh/my-topic")
}

func ntfyAddress(address string) error {
	_, _, err := ntfyTopic(address)
	return err
}

type gotifyBody struct {
	Title    string         `json:"title"`
	Message  string         `json:"message"`
	Priority int            `json:"priority"`
	Extras   map[string]any `json:"extras"`
}

func gotify(t Target, m message.Message) (request, error) {
	b := gotifyBody{
		Title:    m.Title(),
		Message:  joined(m, func(s string) bool { return len(s) <= gotifyMessageBytes }),
		Priority: gotifyPriorities[toneOf(m)],
		Extras:   map[string]any{"client::display": map[string]string{"contentType": "text/plain"}},
	}
	if m.Link != "" {
		b.Extras["client::notification"] = map[string]any{"click": map[string]string{"url": m.Link}}
	}
	body, err := encode(b)
	h := http.Header{}
	h.Set("X-Gotify-Key", t.Token)
	return request{address: strings.TrimRight(t.Address, "/") + "/message", header: h, body: body}, err
}

// gotifyAddress takes the address of the server, which may be in a folder.
func gotifyAddress(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.RawQuery != "" || u.ForceQuery || strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/message") {
		return errors.New("must be that of the server, like https://gotify.example.com, without /message")
	}
	return nil
}

type discordBody struct {
	Embeds          []discordEmbed  `json:"embeds"`
	AllowedMentions discordMentions `json:"allowed_mentions"`
}

type discordEmbed struct {
	Title       string `json:"title"`
	URL         string `json:"url,omitempty"`
	Description string `json:"description"`
	Color       int    `json:"color"`
}

// discordMentions lists who a message may notify. Parse is never nil: without
// a list, Discord notifies everyone who is named.
type discordMentions struct {
	Parse []string `json:"parse"`
}

func discord(t Target, m message.Message) (request, error) {
	body, err := encode(discordBody{
		Embeds: []discordEmbed{{
			Title: discordMarkup.Replace(m.Title()),
			URL:   m.Link,
			Description: discordMarkup.Replace(joined(m, func(s string) bool {
				return len(utf16.Encode([]rune(discordMarkup.Replace(s)))) <= discordDescriptionChars
			})),
			Color: discordColours[toneOf(m)],
		}},
		AllowedMentions: discordMentions{Parse: []string{}},
	})
	return request{address: t.Address, header: http.Header{}, body: body}, err
}

// discordMarkup escapes what Discord reads as markup, in names mostly: styles,
// links, mentions, emoji, dates. The marks that only count at the start of a
// line (lists, quotes, headings) never are: Marineris's own words start a line,
// or a name does, and then its first characters are escaped too.
var discordMarkup = func() *strings.Replacer {
	var pairs []string
	for _, c := range "\\*_~`|<>[]()#:@-+." {
		pairs = append(pairs, string(c), "\\"+string(c))
	}
	return strings.NewReplacer(pairs...)
}()

var discordPathRE = regexp.MustCompile(`^/api(/v[0-9]+)?/webhooks/[0-9]+/[-_A-Za-z0-9]+$`)

func discordAddress(address string) error {
	if u, err := url.Parse(address); err != nil || !discordPathRE.MatchString(u.Path) {
		return errors.New("must be that of a Discord webhook, like https://discord.com/api/webhooks/123/abc")
	}
	return nil
}
