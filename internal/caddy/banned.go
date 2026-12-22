package caddy

import _ "embed"

// bannedPage is what a visitor refused by CrowdSec reads. Caddy serves it from
// its configuration, so it works while Marineris is down. It says neither why
// nor for how long.
//
//go:embed banned.html
var bannedPage string

// bannedAddress is the one value inserted into the page: what the pattern of
// bannedErrors found, so nothing but the characters of an IP address.
const bannedAddress = "{http.regexp.banned.0}"

// bannedErrors are the error routes of a server whose sites carry the CrowdSec
// handler. The page answers CrowdSec's refusals only, which its handler marks
// with the variable crowdsec.remediation; for any other error no route
// answers, and Caddy sends the bare status as it does without error routes.
func bannedErrors() obj {
	return obj{"routes": []obj{
		{
			"match": []obj{{
				"vars":        obj{"{http.error.status_code}": []string{"403"}},
				"not":         []obj{{"vars": obj{"crowdsec.remediation": []string{""}}}},
				"vars_regexp": obj{"client_ip": obj{"name": "banned", "pattern": "^[0-9A-Fa-f:.]+$"}},
			}},
			"handle": []obj{{
				"handler":     "static_response",
				"status_code": 403,
				"headers": obj{
					"Content-Type":            []string{"text/html; charset=utf-8"},
					"Cache-Control":           []string{"no-store"},
					"Content-Security-Policy": []string{"default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"},
					"X-Content-Type-Options":  []string{"nosniff"},
					"Referrer-Policy":         []string{"no-referrer"},
				},
				"body": bannedPage,
			}},
		},
		// With error routes, Caddy logs an error they let through at the debug
		// level only, and nobody would learn why an app cannot be reached.
		// Failing again keeps the reason in the log and the same bare status.
		{
			"match":  []obj{{"vars_regexp": obj{"{http.error.status_code}": obj{"pattern": "^(5[0-9][0-9])?$"}}}},
			"handle": []obj{{"handler": "error", "error": "{http.error}"}},
		},
	}}
}

// answerBanned gives a server the page of a banned visitor, while CrowdSec is
// on.
func answerBanned(in Input, server obj) {
	if crowdsecOn(in) {
		server["errors"] = bannedErrors()
	}
}
