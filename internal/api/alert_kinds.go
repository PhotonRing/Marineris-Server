package api

import (
	"fmt"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/services"
	"github.com/photonring/marineris-server/internal/store"
)

// What the Alerts say, by the kind of their subject.

// The kinds of subjects of the Alerts. The disk of the data is apart, without a
// name: another one may be called "Data" too.
const (
	kindDataDisk = "data_disk"
	kindDisk     = "disk"
	// The memory of the server: one, without a name.
	kindMemory = "memory"
	// By component, whose last change failed, or whose Override is suspended.
	kindConfigChange = "config_change"
	kindOverride     = "override"
	// Caddy's place on the apps network: one, without a name.
	kindAppsNetwork = "apps_network"
	kindDNSProfile  = "dns_profile"
	// A stack, whose last Automatic update failed.
	kindAutomaticUpdate = "automatic_update"
	kindComponent       = "component"
	// A service has one Alert at a time, whatever is wrong with it. Its subject is
	// a services.Name.
	kindService = "service"
	// A Destination, by its ID in the settings.
	kindDestination = "destination"
)

// alertKind is how the Alerts of a kind are put into words.
type alertKind struct {
	// title names what is wrong, in a few words.
	title func(store.Alert) string
	// subject names what the Alert is about; nil when it is the subject itself.
	subject func(store.Alert) string
	// value is the figure of an open Alert, nil when it has none. Once it is closed,
	// the last one is no longer true.
	value func(store.Alert) string
	// says is what it says without any error text (openAlerts adds those), and the
	// page where one can act.
	says func(store.Alert) (message, link string)
}

var alertKinds = map[string]alertKind{
	kindDataDisk: {
		title:   always("Disk nearly full"),
		subject: always("Marineris's data"),
		value:   percentValue,
		says: func(a store.Alert) (string, string) {
			return fmt.Sprintf("The disk of Marineris's data is %d %% full.", a.Figures.Percent), "/storage"
		},
	},
	kindDisk: {
		title: always("Disk nearly full"),
		value: percentValue,
		says: func(a store.Alert) (string, string) {
			// Its graph tells since when it fills up.
			return fmt.Sprintf("The disk %q is %d %% full.", a.Subject, a.Figures.Percent), "/dashboard"
		},
	},
	kindMemory: {
		title:   always("Memory nearly full"),
		subject: always("The server"),
		value:   percentValue,
		says: func(a store.Alert) (string, string) {
			return fmt.Sprintf("The server's memory is %d %% full.", a.Figures.Percent), "/dashboard"
		},
	},
	kindComponent: {title: always("Component down"), subject: componentName, says: sayComponent},
	kindConfigChange: {
		title:   always("Configuration change failed"),
		subject: componentName,
		says: func(a store.Alert) (string, string) {
			return "The last " + a.Subject + " configuration change failed.", "/proxy"
		},
	},
	kindOverride: {
		title:   always("Override suspended"),
		subject: componentName,
		says: func(a store.Alert) (string, string) {
			name := componentName(a)
			return "The " + name + " Override is suspended: " + name + " runs without it.", "/proxy"
		},
	},
	kindAppsNetwork: {
		title:   always("Not on the apps network"),
		subject: always(componentNames[componentCaddy]),
		says: func(store.Alert) (string, string) {
			return "Caddy is not on the apps network as it should be.", "/proxy"
		},
	},
	kindDNSProfile: {
		title: always("DNS profile test failed"),
		says: func(a store.Alert) (string, string) {
			return "DNS profile \"" + a.Subject + "\" failed its last test.", "/dns"
		},
	},
	kindAutomaticUpdate: {
		title: always("Automatic update failed"),
		says: func(a store.Alert) (string, string) {
			return "The last Automatic update of the stack " + a.Subject + " failed.", stackPage(a.Subject)
		},
	},
	kindCertificate: {
		title: always("Certificate renewal late"),
		value: func(a store.Alert) string {
			if a.Figures.Expired {
				return "expired on " + certificateEnd(a)
			}
			return "ends on " + certificateEnd(a)
		},
		says: func(a store.Alert) (string, string) {
			if a.Figures.Expired {
				return fmt.Sprintf("The certificate of %s was not renewed: it expired on %s.", a.Subject, certificateEnd(a)), "/domains"
			}
			return fmt.Sprintf("The certificate of %s should have been renewed: it ends on %s.", a.Subject, certificateEnd(a)), "/domains"
		},
	},
	kindService: {
		title: func(a store.Alert) string {
			switch a.Type {
			case services.Looping:
				return "Service restarting in a loop"
			case services.Unhealthy:
				return "Service unhealthy"
			}
			return "Service stopped"
		},
		subject: func(a store.Alert) string {
			if n := services.ParseName(a.Subject); n.Stack != "" {
				return n.Name + " of " + n.Stack
			}
			return a.Subject
		},
		value: func(a store.Alert) string {
			if a.Type == services.Unhealthy {
				return ""
			}
			return exitValue(a.Figures)
		},
		says: func(a store.Alert) (string, string) { return sayServiceAlert(a), "/containers" },
	},
	kindDestination: {
		title:   always("Sending fails"),
		subject: func(a store.Alert) string { return a.Figures.Name },
		value:   whyBroken,
		says: func(a store.Alert) (string, string) {
			if _, webhook := store.WebhookOf(a.Subject); webhook {
				return fmt.Sprintf("The webhook %q does not get the Alerts: %s. Once it is repaired, send it a test.", a.Figures.Name, whyBroken(a)), "/webhooks"
			}
			return "The Alerts do not go out by e-mail: " + whyBroken(a) + ". Once it is repaired, send a test e-mail.", "/proxy"
		},
	},
}

func alertTitle(a store.Alert) string {
	if title := alertKinds[a.Kind].title; title != nil {
		return title(a)
	}
	return a.Type
}

func alertSubject(a store.Alert) string {
	if subject := alertKinds[a.Kind].subject; subject != nil {
		return subject(a)
	}
	return a.Subject
}

func alertValue(a store.Alert) string {
	if value := alertKinds[a.Kind].value; value != nil {
		return value(a)
	}
	return ""
}

func sayAlert(a store.Alert) (message, link string) {
	if says := alertKinds[a.Kind].says; says != nil {
		return says(a)
	}
	return a.Type + ": " + a.Subject, ""
}

func always(text string) func(store.Alert) string { return func(store.Alert) string { return text } }

func percentValue(a store.Alert) string { return fmt.Sprintf("%d %%", a.Figures.Percent) }

func certificateEnd(a store.Alert) string { return a.Figures.Ends.Format("2 January 2006") }

func componentName(a store.Alert) string { return componentNames[a.Subject] }

var componentNames = map[string]string{
	componentDocker: "Docker", configmgr.Caddy: "Caddy", configmgr.Authelia: "Authelia", componentValkey: "Valkey", componentCrowdSec: "CrowdSec",
}

func sayServiceAlert(a store.Alert) string {
	service, code := sayService(a.Subject), fmt.Sprintf("exit code %d", a.Figures.ExitCode)
	if a.Figures.OutOfMemory {
		code += ", out of memory"
	}
	switch {
	case a.Type == services.Looping:
		return service + " restarts in a loop. It last ended with " + code + "."
	case a.Type == services.Unhealthy:
		return service + " runs, but its health check fails."
	case a.Figures.Unseen:
		return service + " no longer runs. It ended with " + code + " while Marineris was not watching: nobody saw why."
	}
	return service + " stopped by itself, with " + code + "."
}

// sayService begins a sentence about the subject of kindService.
func sayService(subject string) string {
	n := services.ParseName(subject)
	if n.Stack == "" {
		return fmt.Sprintf("The container %q", n.Name)
	}
	return fmt.Sprintf("The service %q of %q", n.Name, n.Stack)
}

func sayComponent(a store.Alert) (message, link string) {
	switch a.Subject {
	case componentDocker:
		return "Docker is not reachable through the socket proxy.", "/containers"
	case componentCaddy:
		return "Caddy does not answer: your routes may not work.", "/containers"
	case componentAuthelia:
		return "Authelia does not answer: nobody can sign in through the portal.", "/containers"
	case componentValkey:
		return "Valkey does not work: nobody can sign in through the portal without it.", "/containers"
	}
	problem := "CrowdSec does not answer"
	switch a.Figures.Reason {
	case codeCrowdSecSlow:
		problem = "CrowdSec takes too long to answer"
	case codeCrowdSecRefused:
		problem = "CrowdSec refuses Marineris's account: restart CrowdSec's container, which registers it again"
	case codeCrowdSecFailed:
		problem = "CrowdSec answered with an error; see the log of Marineris"
	}
	return problem + ". Your routes still work, but Bans cannot be seen or lifted until this is repaired.", "/crowdsec"
}

func whyBroken(a store.Alert) string {
	return sayFailure(a.Subject, alerts.Failure{Status: a.Figures.Status, Why: a.Figures.Reason})
}

// exitValue is how a container ended.
func exitValue(f store.AlertFigures) string {
	value := fmt.Sprintf("exit code %d", f.ExitCode)
	if f.OutOfMemory {
		value += ", out of memory"
	}
	if f.Unseen {
		value += ", nobody saw why"
	}
	return value
}

func stackPage(name string) string { return "/stacks/" + name }
