// CrowdSec's switch in the static demo: internal/api/crowdsec_switch.go.
export function demoSwitch({ db, ok, fail, audit, applied, unconfirmed }) {
  function turn(on) {
    if (db.settings.crowdsec_enabled !== on) {
      db.settings.crowdsec_enabled = on;
      applied(on ? 'CrowdSec turned on' : 'CrowdSec turned off');
      audit(on ? 'crowdsec.on' : 'crowdsec.off', '');
    }
    return ok({ enabled: on });
  }
  return {
    routes: [
      ['POST', '/api/crowdsec/enable', () => turn(true)],
      ['POST', '/api/crowdsec/disable', () => unconfirmed() ?? turn(false)],
    ],
    // What the general settings answer to another value, or null.
    refusedInSettings: (on) =>
      on === undefined || on === db.settings.crowdsec_enabled
        ? null
        : fail(400, 'invalid', 'crowdsec_enabled: cannot be changed here: turn CrowdSec on or off on the CrowdSec page', { field: 'crowdsec_enabled' }),
  };
}
