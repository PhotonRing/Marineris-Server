package api

import "github.com/photonring/marineris-server/internal/crowdsec"

// behaviours says in plain words what each scenario of CrowdSec recognises:
// those of the collections in deploy/compose.yml and of the ones they bring
// (base-http-scenarios, http-cve, and linux with sshd, which the image
// installs). To list them: `name:` in /etc/crowdsec/scenarios/*.yaml, where a
// file may hold several.
var behaviours = map[string]string{
	// Requests that look for a way in
	"crowdsecurity/http-probing":                 "Tried many addresses that do not exist",
	"crowdsecurity/http-crawl-non_statics":       "Went through many pages very quickly",
	"crowdsecurity/http-sensitive-files":         "Looked for files that should stay private",
	"crowdsecurity/http-admin-interface-probing": "Looked for administration pages",
	"crowdsecurity/http-backdoors-attempts":      "Looked for a way in left by another attacker",
	"crowdsecurity/http-technology-probing":      "Looked for which software the server runs",
	"crowdsecurity/http-cve-probing":             "Looked for software with known flaws",
	"crowdsecurity/http-wordpress-scan":          "Looked for weak spots of WordPress",
	"crowdsecurity/http-sap-interface-probing":   "Looked for SAP pages",
	"crowdsecurity/http-open-proxy":              "Tried to use the server to reach other sites",
	"crowdsecurity/http-bad-user-agent":          "Used a program known for scanning or attacks",
	"ltsich/http-w00tw00t":                       "Used the scanner w00tw00t",
	"crowdsecurity/http-path-traversal-probing":  "Tried to read files outside the site",
	"crowdsecurity/http-sqli-probbing-detection": "Tried to slip commands into a database (SQL injection)",
	"crowdsecurity/http-xss-probbing":            "Tried to slip a script into a page (XSS)",
	"crowdsecurity/http-generic-test":            "Tested that CrowdSec works",

	// Passwords
	"crowdsecurity/http-generic-bf":    "Tried many passwords (HTTP sign-in)",
	"LePresidente/http-generic-401-bf": "Sent many sign-ins that were refused",
	"LePresidente/http-generic-403-bf": "Sent many requests that were forbidden",

	// Known flaws
	"crowdsecurity/apache_log4j2_cve-2021-44228":       "Tried a known flaw of Log4j (CVE-2021-44228)",
	"crowdsecurity/CVE-2017-9841":                      "Tried a known flaw of PHPUnit (CVE-2017-9841)",
	"crowdsecurity/CVE-2019-18935":                     "Tried a known flaw of Telerik UI (CVE-2019-18935)",
	"crowdsecurity/CVE-2022-26134":                     "Tried a known flaw of Confluence (CVE-2022-26134)",
	"crowdsecurity/CVE-2022-35914":                     "Tried a known flaw of GLPI (CVE-2022-35914)",
	"crowdsecurity/CVE-2022-37042":                     "Tried a known flaw of Zimbra (CVE-2022-37042)",
	"crowdsecurity/CVE-2022-41082":                     "Tried a known flaw of Microsoft Exchange (CVE-2022-41082)",
	"crowdsecurity/CVE-2022-41697":                     "Tried a known flaw of Ghost (CVE-2022-41697)",
	"crowdsecurity/CVE-2022-42889":                     "Tried a known flaw of Apache Commons Text (CVE-2022-42889)",
	"crowdsecurity/CVE-2022-44877":                     "Tried a known flaw of CentOS Web Panel (CVE-2022-44877)",
	"crowdsecurity/CVE-2022-46169-bf":                  "Looked for a known flaw of Cacti (CVE-2022-46169)",
	"crowdsecurity/CVE-2022-46169-cmd":                 "Tried a known flaw of Cacti (CVE-2022-46169)",
	"crowdsecurity/CVE-2023-22515":                     "Tried a known flaw of Confluence (CVE-2023-22515)",
	"crowdsecurity/CVE-2023-22518":                     "Tried a known flaw of Confluence (CVE-2023-22518)",
	"crowdsecurity/CVE-2023-49103":                     "Tried a known flaw of ownCloud (CVE-2023-49103)",
	"crowdsecurity/CVE-2024-0012":                      "Tried a known flaw of Palo Alto firewalls (CVE-2024-0012)",
	"crowdsecurity/CVE-2024-38475":                     "Tried a known flaw of Apache HTTP Server (CVE-2024-38475)",
	"crowdsecurity/CVE-2024-9474":                      "Tried a known flaw of Palo Alto firewalls (CVE-2024-9474)",
	"crowdsecurity/f5-big-ip-cve-2020-5902":            "Tried a known flaw of F5 BIG-IP (CVE-2020-5902)",
	"crowdsecurity/fortinet-cve-2018-13379":            "Tried a known flaw of Fortinet (CVE-2018-13379)",
	"crowdsecurity/fortinet-cve-2022-40684":            "Tried a known flaw of Fortinet (CVE-2022-40684)",
	"crowdsecurity/grafana-cve-2021-43798":             "Tried a known flaw of Grafana (CVE-2021-43798)",
	"crowdsecurity/http-cve-2021-41773":                "Tried a known flaw of Apache HTTP Server (CVE-2021-41773)",
	"crowdsecurity/http-cve-2021-42013":                "Tried a known flaw of Apache HTTP Server (CVE-2021-42013)",
	"crowdsecurity/jira_cve-2021-26086":                "Tried a known flaw of Jira (CVE-2021-26086)",
	"crowdsecurity/netgear_rce":                        "Tried a known flaw of Netgear routers",
	"crowdsecurity/pulse-secure-sslvpn-cve-2019-11510": "Tried a known flaw of Pulse Secure (CVE-2019-11510)",
	"crowdsecurity/spring4shell_cve-2022-22965":        "Tried a known flaw of Spring (CVE-2022-22965)",
	"crowdsecurity/thinkphp-cve-2018-20062":            "Tried a known flaw of ThinkPHP (CVE-2018-20062)",
	"crowdsecurity/vmware-cve-2022-22954":              "Tried a known flaw of VMware (CVE-2022-22954)",
	"crowdsecurity/vmware-vcenter-vmsa-2021-0027":      "Tried a known flaw of VMware vCenter (VMSA-2021-0027)",

	// SSH: installed by the image, but only Caddy's log is read
	"crowdsecurity/ssh-bf":                      "Tried many passwords (SSH)",
	"crowdsecurity/ssh-bf_user-enum":            "Tried many usernames (SSH)",
	"crowdsecurity/ssh-slow-bf":                 "Tried many passwords slowly (SSH)",
	"crowdsecurity/ssh-slow-bf_user-enum":       "Tried many usernames slowly (SSH)",
	"crowdsecurity/ssh-time-based-bf":           "Tried passwords at regular intervals (SSH)",
	"crowdsecurity/ssh-time-based-bf_user-enum": "Tried usernames at regular intervals (SSH)",
	"crowdsecurity/ssh-refused-conn":            "Was refused by the SSH server",
	"crowdsecurity/ssh-cve-2024-6387":           "Tried a known flaw of OpenSSH (CVE-2024-6387)",
	"crowdsecurity/ssh-generic-test":            "Tested that CrowdSec works (SSH)",
}

// behaviour says what a scenario recognises; CrowdSec's own name for one that
// Marineris does not know.
func behaviour(scenario string) string {
	if words, known := behaviours[scenario]; known {
		return words
	}
	return plainText(scenario, shownName)
}

// reasonOf says why a decision was taken: the behaviour, or what the
// Administrator wrote.
func reasonOf(d crowdsec.Decision) string {
	if d.Origin == crowdsec.OriginDetection {
		return behaviour(d.Scenario)
	}
	return d.Scenario
}
