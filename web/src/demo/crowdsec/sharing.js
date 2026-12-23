// Whether detected attacks are shared, on the demo's server: like
// internal/api/sharing.go, with a CrowdSec that always restarts.
export function demoSharing({ ok, fail, audit, refused }) {
  let sharing = true;
  const view = () => ({ sharing, sharing_applied: true });

  function choose({ enabled }) {
    if (typeof enabled !== 'boolean') return refused('crowdsec.sharing', '', fail(400, 'invalid', 'enabled: must be true or false', { field: 'enabled' }));
    sharing = enabled;
    audit('crowdsec.sharing', sharing ? 'on' : 'off');
    return ok(view());
  }

  return { view, routes: [['POST', '/api/crowdsec/sharing', (p, b) => choose(b)]] };
}
