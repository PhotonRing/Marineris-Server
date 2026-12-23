// Package release asks GitHub which version of Marineris is the latest one
// released. The request does not say which version runs here.
package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/publichttp"
)

const (
	project = "PhotonRing/Marineris-Server"
	github  = "https://github.com/" + project
	api     = "https://api.github.com"

	timeout = 15 * time.Second
	// maxAnswer leaves room for the notes: GitHub stops them at 125,000 characters.
	maxAnswer = 1 << 20
	userAgent = "release-client/1"
)

// Version is the number of a version: 0.2.8. The zero value is none.
type Version struct {
	major, minor, patch uint64
	// pre is what follows the number in a pre-release: "rc.1".
	pre string
}

// Parse reads "0.2.8" or "v0.2.8", pre-releases included ("0.3.0-rc.1"). It
// returns false for anything else, such as "dev".
func Parse(s string) (Version, bool) {
	number, pre, hasPre := strings.Cut(strings.TrimPrefix(s, "v"), "-")
	parts := strings.Split(number, ".")
	if len(parts) != 3 || hasPre && !validPre(pre) {
		return Version{}, false
	}
	var n [3]uint64
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 10, 32)
		if err != nil || strconv.FormatUint(v, 10) != p { // "+1", "01"
			return Version{}, false
		}
		n[i] = v
	}
	return Version{n[0], n[1], n[2], pre}, true
}

func validPre(s string) bool {
	return s != "" && len(s) <= 64 && strings.Trim(s, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ.-") == ""
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
	if v.pre != "" {
		s += "-" + v.pre
	}
	return s
}

// Final tells a release from a pre-release.
func (v Version) Final() bool { return v.pre == "" }

// NewerThan tells whether the release v came after o. A pre-release comes before
// the release of the same number; two pre-releases of one number are not
// compared, since none is ever announced.
func (v Version) NewerThan(o Version) bool {
	switch {
	case v.major != o.major:
		return v.major > o.major
	case v.minor != o.minor:
		return v.minor > o.minor
	case v.patch != o.patch:
		return v.patch > o.patch
	}
	return v.Final() && !o.Final()
}

// NotesURL is the page of the release.
func (v Version) NotesURL() string { return github + "/releases/tag/v" + v.String() }

// RunbookURL is the upgrade runbook as that version has it.
func (v Version) RunbookURL() string {
	return github + "/blob/v" + v.String() + "/docs/runbooks/upgrade.md"
}

// Client asks GitHub.
type Client struct {
	http *http.Client
	api  string
}

// New returns a Client.
func New() *Client { return NewWithHTTP(publichttp.NewClient(timeout), api) }

// NewWithHTTP is New for tests, which give it a publichttp.NewTestClient that
// reaches their own server, at the address api.
func NewWithHTTP(c *http.Client, api string) *Client { return &Client{http: c, api: api} }

// Latest is the latest release, never a pre-release.
func (c *Client) Latest(ctx context.Context) (Version, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+"/repos/"+project+"/releases/latest", nil)
	if err != nil {
		return Version{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.http.Do(req)
	if err != nil {
		return Version{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Version{}, fmt.Errorf("GitHub: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return Version{}, err
	}
	if len(body) > maxAnswer {
		return Version{}, errors.New("GitHub: answer too large")
	}
	var latest struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(body, &latest); err != nil {
		return Version{}, errors.New("GitHub: answer is not the JSON expected")
	}
	v, ok := Parse(latest.Tag)
	if !ok || !v.Final() || latest.Draft || latest.Prerelease {
		return Version{}, errors.New("GitHub: the latest release is not a version")
	}
	return v, nil
}
