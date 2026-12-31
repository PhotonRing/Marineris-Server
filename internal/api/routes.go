package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/store"
)

// Access levels.
type Access int

const (
	// Public routes need no session.
	Public Access = iota
	// SetupOnly routes work only while first-run setup is pending.
	SetupOnly
	// Authed routes need a valid session (and the CSRF token for unsafe
	// methods).
	Authed
	// StepUp routes additionally need a recent password+TOTP or passkey
	// proof (see StepUpWindow).
	StepUp
	// Ticket routes are pages on the portal's host (edge listener only):
	// no session there, a one-time credential instead (the ticket of the
	// page adding an Authelia passkey, or an Invite's or Reset link's
	// token), and requests from a portal host.
	Ticket
	// Visitors routes answer people who are not signed in, while the Hub is
	// open to them (visitors.go): edge listener only, read-only, under
	// visitorsPrefix. Authelia lets them through without a sign-in, so any
	// identity in the request is ignored.
	Visitors
)

func (a Access) String() string {
	return [...]string{"public", "setup", "authed", "stepup", "ticket", "visitors"}[a]
}

// Who may call a route, next to its access level. There is no default: the
// zero value is refused at start-up (mustValidRoutes).
type Who int

const (
	unclassified Who = iota
	// Anyone: routes without a session (Public, SetupOnly, Ticket, Visitors).
	Anyone
	// AnyUser: any signed-in User (their session, Account and the Hub).
	AnyUser
	// Administrator: members of the admins Group.
	Administrator
	// ProxyAdmin: the Owner or a Proxy & SSO Administrator.
	ProxyAdmin
	// Owner: the Owner only.
	Owner
)

func (w Who) String() string {
	return [...]string{"?", "anyone", "user", "admin", "proxy", "owner"}[w]
}

// Route is one API endpoint.
type Route struct {
	Method  string
	Pattern string
	Access  Access
	Who     Who
	// LocalOnly routes are only registered on the local listener.
	LocalOnly bool
	Handler   func(http.ResponseWriter, *http.Request, *reqCtx) error
}

// validateRoutes checks that every route states who may call it, in a way
// that fits its access level: Anyone exactly for routes without a session.
// Visitors routes, and only they, are under visitorsPrefix, and they only read.
func validateRoutes(routes []Route) error {
	for _, rt := range routes {
		sessionless := rt.Access == Public || rt.Access == SetupOnly || rt.Access == Ticket || rt.Access == Visitors
		switch {
		case rt.Who <= unclassified || rt.Who > Owner:
			return fmt.Errorf("%s %s: no decision on who may call it", rt.Method, rt.Pattern)
		case sessionless != (rt.Who == Anyone):
			return fmt.Errorf("%s %s: %s access cannot be called by %s", rt.Method, rt.Pattern, rt.Access, rt.Who)
		case (rt.Access == Visitors) != strings.HasPrefix(rt.Pattern, visitorsPrefix):
			return fmt.Errorf("%s %s: %s access does not go with this path", rt.Method, rt.Pattern, rt.Access)
		case rt.Access == Visitors && (rt.Method != http.MethodGet || rt.LocalOnly):
			return fmt.Errorf("%s %s: visitors routes are GET, on the edge listener", rt.Method, rt.Pattern)
		}
	}
	return nil
}

func mustValidRoutes(routes []Route) {
	if err := validateRoutes(routes); err != nil {
		panic("api route table: " + err.Error())
	}
}

// table is the single list of API endpoints. The security tests iterate it
// and compare it with a golden list, so every new endpoint must be reviewed.
// Each route states who may call it; settings PUT also checks the fields
// that need a Proxy & SSO Administrator (handleSettingsPut).
func (s *Server) table() []Route {
	G, P, U, D := http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete
	return []Route{
		// Public
		{G, "/api/health", Public, Anyone, false, s.handleHealth},
		{G, "/api/meta", Public, Anyone, false, s.handleMeta},
		{G, "/api/branding/{asset}", Public, Anyone, false, s.handleBrandingAsset},

		// First-run setup (local listener only, before setup)
		{P, "/api/setup/begin", SetupOnly, Anyone, true, s.handleSetupBegin},
		{P, "/api/setup/finish", SetupOnly, Anyone, true, s.handleSetupFinish},

		// Authentication
		{P, "/api/auth/login", Public, Anyone, false, s.handleLogin},
		{P, "/api/auth/login/mfa", Public, Anyone, false, s.handleLoginMFA},
		{P, "/api/auth/passkey/begin", Public, Anyone, false, s.handlePasskeyLoginBegin},
		{P, "/api/auth/passkey/finish", Public, Anyone, false, s.handlePasskeyLoginFinish},
		{G, "/api/auth/session", Authed, AnyUser, false, s.handleSession},
		{P, "/api/auth/logout", Authed, AnyUser, false, s.handleLogout},
		{P, "/api/auth/reauth", Authed, AnyUser, false, s.handleReauth},

		// Account
		{G, "/api/account/passkeys", Authed, AnyUser, false, s.handlePasskeyList},
		{P, "/api/account/passkeys/begin", StepUp, AnyUser, false, s.handlePasskeyRegisterBegin},
		{P, "/api/account/passkeys/finish", StepUp, AnyUser, false, s.handlePasskeyRegisterFinish},
		{D, "/api/account/passkeys/{id}", StepUp, AnyUser, false, s.handlePasskeyDelete},
		{P, "/api/account/password", StepUp, AnyUser, false, s.handlePasswordChange},
		{P, "/api/account/recovery-codes", StepUp, AnyUser, false, s.handleRecoveryCodes},
		{P, "/api/account/totp/begin", StepUp, AnyUser, false, s.handleTOTPBegin},
		{P, "/api/account/totp/finish", StepUp, AnyUser, false, s.handleTOTPFinish},
		{P, "/api/account/sessions/revoke-others", Authed, AnyUser, false, s.handleRevokeOthers},
		{U, "/api/account/alert-emails", Authed, Administrator, false, s.handleAlertEmails},
		{G, "/api/account/authelia-passkeys", Authed, AnyUser, false, s.handleAutheliaPasskeyList},
		{P, "/api/account/authelia-passkeys", StepUp, AnyUser, false, s.handleAutheliaPasskeyAdd},
		{D, "/api/account/authelia-passkeys/{id}", StepUp, AnyUser, false, s.handleAutheliaPasskeyDelete},

		// The page adding an Authelia passkey, on the portal's host
		{P, caddy.PortalPasskeyPath + "/api/begin", Ticket, Anyone, false, s.handlePortalPasskeyBegin},
		{P, caddy.PortalPasskeyPath + "/api/finish", Ticket, Anyone, false, s.handlePortalPasskeyFinish},

		// The page opening Invites and Reset links, on the portal's host
		{P, caddy.PortalLinkPath + "/api/read", Ticket, Anyone, false, s.handleLinkRead},
		{P, caddy.PortalLinkPath + "/api/totp", Ticket, Anyone, false, s.handleLinkTOTP},
		{P, caddy.PortalLinkPath + "/api/passkey", Ticket, Anyone, false, s.handleLinkPasskey},
		{P, caddy.PortalLinkPath + "/api/finish", Ticket, Anyone, false, s.handleLinkFinish},

		// The Hub of people who are not signed in, while it is open to them.
		// A new path also needs a place on Authelia's list (visitorsPaths,
		// internal/authelia).
		{G, visitorsPrefix + "hub", Visitors, Anyone, false, s.handleVisitorsHub},
		{G, visitorsPrefix + "icons/{id}/image", Visitors, Anyone, false, s.handleVisitorsIcon},
		{G, visitorsPrefix + "brand/{asset}", Visitors, Anyone, false, s.handleBrandingAsset},

		// Hub (app launcher) and system widgets
		{G, "/api/hub", Authed, AnyUser, false, s.handleHub},
		{G, "/api/hub/icons/{id}/image", Authed, AnyUser, false, s.handleHubIcon},
		{G, "/api/system/stats", Authed, Administrator, false, s.handleSystemStats},
		{U, "/api/routes/{id}/icon", Authed, Administrator, false, s.handleRouteIconSet},
		{D, "/api/routes/{id}/icon", Authed, Administrator, false, s.handleRouteIconDelete},

		// Overview, settings, audit
		{G, "/api/overview", Authed, Administrator, false, s.handleOverview},
		{G, "/api/alerts", Authed, Administrator, false, s.handleAlerts},
		{G, "/api/alerts/history", Authed, Administrator, false, s.handleAlertHistory},
		{G, "/api/alerts/settings", Authed, Administrator, false, s.handleAlertSettingsGet},
		{U, "/api/alerts/settings", StepUp, Administrator, false, s.handleAlertSettingsPut},
		{G, "/api/alerts/heartbeat", Authed, Administrator, false, s.handleHeartbeatGet},
		{U, "/api/alerts/heartbeat", StepUp, Administrator, false, s.handleHeartbeatPut},
		{D, "/api/alerts/heartbeat", StepUp, Administrator, false, s.handleHeartbeatDelete},
		{P, "/api/alerts/{id}/mute", Authed, Administrator, false, s.handleAlertMute(true)},
		{P, "/api/alerts/{id}/unmute", Authed, Administrator, false, s.handleAlertMute(false)},
		{P, "/api/alerts/{id}/close", Authed, Administrator, false, s.handleAlertClose},
		{G, "/api/measurements/server", Authed, Administrator, false, s.handleServerMeasurements},
		{G, "/api/measurements/services", Authed, Administrator, false, s.handleServicesMeasurements},
		{G, "/api/settings", Authed, Administrator, false, s.handleSettingsGet},
		{U, "/api/settings", StepUp, Administrator, false, s.handleSettingsPut},
		{G, "/api/audit", Authed, Administrator, false, s.handleAudit},
		{U, "/api/branding", StepUp, Administrator, false, s.handleBrandingPut},
		{U, "/api/branding/{asset}", StepUp, Administrator, false, s.handleBrandingAssetPut},
		{D, "/api/branding/{asset}", StepUp, Administrator, false, s.handleBrandingAssetDelete},

		// Users (who may be acted on: mayActOn, people.go). An update that
		// changes the e-mail also needs a step-up (handleUserUpdate).
		{G, "/api/users", Authed, Administrator, false, s.handleUserList},
		{G, "/api/users/{id}", Authed, Administrator, false, s.handleUserGet},
		{U, "/api/users/{id}", Authed, Administrator, false, s.handleUserUpdate},
		{U, "/api/users/{id}/groups", Authed, Administrator, false, s.handleUserGroups},
		{P, "/api/users/{id}/disable", Authed, Administrator, false, s.handleUserDisable(true)},
		{P, "/api/users/{id}/enable", Authed, Administrator, false, s.handleUserDisable(false)},
		{D, "/api/users/{id}", StepUp, Administrator, false, s.handleUserDelete},

		// Invites and Reset links (shown once when created)
		{P, "/api/invites", StepUp, Administrator, false, s.handleInviteCreate},
		{G, "/api/links", Authed, Administrator, false, s.handleLinkList},
		{D, "/api/links/{id}", Authed, Administrator, false, s.handleLinkRevoke},
		{P, "/api/users/{id}/reset", StepUp, Administrator, false, s.handleResetCreate},

		// Groups (built-ins are listed but changed only by the Owner)
		{G, "/api/groups", Authed, Administrator, false, s.handleGroupList},
		{P, "/api/groups", Authed, Administrator, false, s.handleGroupCreate},
		{U, "/api/groups/{name}", Authed, Administrator, false, s.handleGroupRename},
		{D, "/api/groups/{name}", StepUp, Administrator, false, s.handleGroupDelete},
		{U, "/api/groups/{name}/members/{id}", Authed, Administrator, false, s.handleGroupMember(true)},
		{D, "/api/groups/{name}/members/{id}", Authed, Administrator, false, s.handleGroupMember(false)},

		// Owner powers: the built-in Groups' members (these literal paths
		// win over /api/groups/{name}/...) and ownership handover
		{U, "/api/groups/admins/members/{id}", StepUp, Owner, false, s.handleBuiltinMember(store.GroupAdmins, true)},
		{D, "/api/groups/admins/members/{id}", StepUp, Owner, false, s.handleBuiltinMember(store.GroupAdmins, false)},
		{U, "/api/groups/proxy-admins/members/{id}", StepUp, Owner, false, s.handleBuiltinMember(store.GroupProxyAdmins, true)},
		{D, "/api/groups/proxy-admins/members/{id}", StepUp, Owner, false, s.handleBuiltinMember(store.GroupProxyAdmins, false)},
		{P, "/api/owner", StepUp, Owner, false, s.handleOwnerTransfer},

		// DNS profiles
		{G, "/api/dns/providers", Authed, Administrator, false, s.handleDNSProviders},
		{G, "/api/dns/profiles", Authed, Administrator, false, s.handleDNSList},
		{P, "/api/dns/profiles", Authed, Administrator, false, s.handleDNSCreate},
		{U, "/api/dns/profiles/{id}", StepUp, Administrator, false, s.handleDNSUpdate},
		{D, "/api/dns/profiles/{id}", StepUp, Administrator, false, s.handleDNSDelete},
		{P, "/api/dns/profiles/{id}/test", Authed, Administrator, false, s.handleDNSTest},

		// Webhooks
		{G, "/api/webhooks", Authed, Administrator, false, s.handleWebhookList},
		{P, "/api/webhooks", StepUp, Administrator, false, s.handleWebhookAdd},
		{U, "/api/webhooks/{id}", StepUp, Administrator, false, s.handleWebhookChange},
		{D, "/api/webhooks/{id}", StepUp, Administrator, false, s.handleWebhookDelete},
		{P, "/api/webhooks/{id}/test", Authed, Administrator, false, s.handleWebhookTest},

		// Domains and certificates
		{G, "/api/domains", Authed, Administrator, false, s.handleDomainList},
		{P, "/api/domains", Authed, Administrator, false, s.handleDomainCreate},
		{U, "/api/domains/{id}", Authed, Administrator, false, s.handleDomainUpdate},
		{D, "/api/domains/{id}", StepUp, Administrator, false, s.handleDomainDelete},
		{G, "/api/certificates", Authed, Administrator, false, s.handleCertificates},

		// Routes
		{G, "/api/routes", Authed, Administrator, false, s.handleRouteList},
		{P, "/api/routes", Authed, Administrator, false, s.handleRouteCreate},
		{U, "/api/routes/{id}", Authed, Administrator, false, s.handleRouteUpdate},
		{D, "/api/routes/{id}", Authed, Administrator, false, s.handleRouteDelete},

		// OIDC clients (the Client secret is shown once, when created or replaced)
		{G, "/api/oidc-clients", Authed, Administrator, false, s.handleOIDCClientList},
		{P, "/api/oidc-clients", StepUp, Administrator, false, s.handleOIDCClientCreate},
		{G, "/api/oidc-clients/{id}", Authed, Administrator, false, s.handleOIDCClientGet},
		{U, "/api/oidc-clients/{id}", Authed, Administrator, false, s.handleOIDCClientUpdate},
		{U, "/api/oidc-clients/{id}/callback-addresses", StepUp, Administrator, false, s.handleOIDCClientCallbacks},
		{P, "/api/oidc-clients/{id}/secret", StepUp, Administrator, false, s.handleOIDCClientSecret},
		{P, "/api/oidc-clients/{id}/enable", Authed, Administrator, false, s.handleOIDCClientEnable(true)},
		{P, "/api/oidc-clients/{id}/disable", Authed, Administrator, false, s.handleOIDCClientEnable(false)},
		{D, "/api/oidc-clients/{id}", StepUp, Administrator, false, s.handleOIDCClientDelete},
		{G, "/api/oidc-presets", Authed, Administrator, false, s.handleOIDCPresetList},

		// CrowdSec: its switch, Bans of this server, Trusted addresses
		{G, "/api/crowdsec/status", Authed, Administrator, false, s.handleCrowdSecStatus},
		{P, "/api/crowdsec/enable", Authed, Administrator, false, s.handleCrowdSecSwitch(true)},
		{P, "/api/crowdsec/disable", StepUp, Administrator, false, s.handleCrowdSecSwitch(false)},
		{P, "/api/crowdsec/sharing", Authed, Administrator, false, s.handleSharingSet},
		{G, "/api/crowdsec/bans", Authed, Administrator, false, s.handleBanList},
		{G, "/api/crowdsec/bans/search", Authed, Administrator, false, s.handleBanSearch},
		{P, "/api/crowdsec/bans", Authed, Administrator, false, s.handleBanAdd},
		{P, "/api/crowdsec/bans/lift", Authed, Administrator, false, s.handleBanLift},
		{G, "/api/crowdsec/detections", Authed, Administrator, false, s.handleDetectionList},
		{G, "/api/crowdsec/detections/{id}", Authed, Administrator, false, s.handleDetection},
		{G, "/api/crowdsec/trusted-addresses", Authed, Administrator, false, s.handleTrustedList},
		{P, "/api/crowdsec/trusted-addresses", StepUp, Administrator, false, s.handleTrustedAdd},
		{G, "/api/crowdsec/trusted-addresses/current", Authed, Administrator, false, s.handleTrustedCurrent},
		{G, "/api/crowdsec/trusted-addresses/effect", Authed, Administrator, false, s.handleTrustedEffect},
		{U, "/api/crowdsec/trusted-addresses/{id}", Authed, Administrator, false, s.handleTrustedChange},
		{U, "/api/crowdsec/trusted-addresses/{id}/extend", StepUp, Administrator, false, s.handleTrustedExtend},
		{D, "/api/crowdsec/trusted-addresses/{id}", Authed, Administrator, false, s.handleTrustedRemove},

		// Containers
		{G, "/api/containers", Authed, Administrator, false, s.handleContainerList},
		{G, "/api/containers/{id}", Authed, Administrator, false, s.handleContainerGet},
		{G, "/api/containers/{id}/logs/live", Authed, Administrator, false, s.handleContainerLiveLog},
		{G, "/api/containers/{id}/logs/download", Authed, Administrator, false, s.handleLogDownload},
		{G, "/api/containers/{id}/measurements", Authed, Administrator, false, s.handleContainerMeasurements},
		{P, "/api/containers/{id}/start", Authed, Administrator, false, s.handleContainerAction("start")},
		{P, "/api/containers/{id}/stop", Authed, Administrator, false, s.handleContainerAction("stop")},
		{P, "/api/containers/{id}/restart", Authed, Administrator, false, s.handleContainerAction("restart")},
		{D, "/api/containers/{id}", StepUp, Administrator, false, s.handleContainerRemove},

		// Stacks
		{G, "/api/stacks", Authed, Administrator, false, s.handleStackList},
		{G, "/api/stack-icons", Authed, Administrator, false, s.handleStackIcons},
		{P, "/api/stacks", Authed, Administrator, false, s.handleStackCreate},
		{P, "/api/stacks/check", Authed, Administrator, false, s.handleStackCheck},
		{G, "/api/stacks/{name}", Authed, Administrator, false, s.handleStackGet},
		{U, "/api/stacks/{name}", Authed, Administrator, false, s.handleStackUpdate},
		{P, "/api/stacks/{name}/accept", StepUp, Owner, false, s.handleStackAccept},
		{P, "/api/stacks/{name}/deploy", Authed, Administrator, false, s.handleStackDeploy},
		{P, "/api/stacks/{name}/down", Authed, Administrator, false, s.handleStackDown},
		{P, "/api/stacks/{name}/restart", Authed, Administrator, false, s.handleStackRestart},
		{P, "/api/stacks/{name}/start", Authed, Administrator, false, s.handleStackStart},
		{P, "/api/stacks/{name}/rename", Authed, Administrator, false, s.handleStackRename},
		{P, "/api/stacks/{name}/update", Authed, Administrator, false, s.handleImageUpdate},
		{P, "/api/stacks/{name}/automatic-failure/close", Authed, Administrator, false, s.handleAutomaticFailureClose},
		{G, "/api/stacks/{name}/services", Authed, Administrator, false, s.handleStackServices},
		{G, "/api/stacks/{name}/volumes", Authed, Administrator, false, s.handleStackVolumes},
		{G, "/api/stacks/{name}/logs/live", Authed, Administrator, false, s.handleStackLiveLog},
		{G, "/api/stacks/{name}/services/{service}/logs/live", Authed, Administrator, false, s.handleServiceLiveLog},
		{G, "/api/stacks/{name}/services/{service}/measurements", Authed, Administrator, false, s.handleServiceMeasurements},
		{U, "/api/stacks/{name}/services/{service}", Authed, Administrator, false, s.handleServiceUpdate},
		{P, "/api/stacks/{name}/services/{service}/start", Authed, Administrator, false, s.handleServiceAction("start")},
		{P, "/api/stacks/{name}/services/{service}/stop", Authed, Administrator, false, s.handleServiceAction("stop")},
		{P, "/api/stacks/{name}/services/{service}/restart", Authed, Administrator, false, s.handleServiceAction("restart")},
		{P, "/api/stacks/{name}/services/{service}/recreate", Authed, Administrator, false, s.handleServiceAction("recreate")},
		{P, "/api/stacks/{name}/services/{service}/update", Authed, Administrator, false, s.handleImageUpdate},
		{P, "/api/stacks/{name}/services/{service}/return", Authed, Administrator, false, s.handleImageReturn},
		{U, "/api/stacks/{name}/services/{service}/automatic", Authed, Administrator, false, s.handleServiceAutomatic},
		{G, "/api/stacks/{name}/icons/{service}/image", Authed, Administrator, false, s.handleServiceIcon},
		{U, "/api/stacks/{name}/icons/{service}", Authed, Administrator, false, s.handleServiceIconSet},
		{D, "/api/stacks/{name}/icons/{service}", Authed, Administrator, false, s.handleServiceIconDelete},
		{D, "/api/stacks/{name}", StepUp, Administrator, false, s.handleStackDelete},

		// The check for Updates
		{G, "/api/updates/check", Authed, Administrator, false, s.handleUpdateCheck},
		{P, "/api/updates/check", Authed, Administrator, false, s.handleUpdateCheckStart},

		// The notice of a new version of Marineris (read with the session)
		{P, "/api/new-version/hide", Authed, Administrator, false, s.handleNewVersionHide},

		// Volumes and networks
		{G, "/api/volumes", Authed, Administrator, false, s.handleVolumeList},
		{D, "/api/volumes/{name}", StepUp, Administrator, false, s.handleVolumeDelete},
		{G, "/api/networks", Authed, Administrator, false, s.handleNetworkList},

		// Configuration history
		{G, "/api/config/summary", Authed, Administrator, false, s.handleConfigSummary},
		{G, "/api/config/authelia/settings", Authed, Administrator, false, s.handleAutheliaSettingsGet},
		{U, "/api/config/authelia/settings", StepUp, ProxyAdmin, false, s.handleAutheliaSettingsPut},
		{G, "/api/config/email", Authed, Administrator, false, s.handleServerEmailGet},
		{U, "/api/config/email", StepUp, ProxyAdmin, false, s.handleServerEmailPut},
		{D, "/api/config/email", StepUp, ProxyAdmin, false, s.handleServerEmailDelete},
		{P, "/api/config/email/test", StepUp, ProxyAdmin, false, s.handleServerEmailTest},
		{G, "/api/config/overrides/{component}", Authed, ProxyAdmin, false, s.handleOverrideGet},
		{U, "/api/config/overrides/{component}", StepUp, ProxyAdmin, false, s.handleOverridePut},
		{D, "/api/config/overrides/{component}", StepUp, ProxyAdmin, false, s.handleOverrideDelete},
		{P, "/api/config/components/{component}/preview", Authed, ProxyAdmin, false, s.handleConfigPreview},
		{G, "/api/config/components/{component}/current", Authed, Administrator, false, s.handleConfigCurrent},
		{G, "/api/config/components/{component}/history", Authed, Administrator, false, s.handleConfigHistory},
		{G, "/api/config/versions/{id}", Authed, Administrator, false, s.handleConfigVersion},
		{P, "/api/config/versions/{id}/rollback", StepUp, ProxyAdmin, false, s.handleConfigRollback},
		{P, "/api/config/apply", Authed, Administrator, false, s.handleConfigApply},
	}
}
