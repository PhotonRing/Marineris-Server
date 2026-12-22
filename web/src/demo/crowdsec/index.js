// CrowdSec in the static demo: the answers of internal/api/crowdsec.go, from
// sample data. One module per part of the page; each takes what it needs of
// the others.
import { demoBans } from './bans.js';
import { demoTrusted } from './trusted.js';

export function crowdsecRoutes({ db, ok, fail, audit, unconfirmed }) {
  // A refusal, in the audit log too.
  function refused(action, target, answer) {
    audit(action, target, answer.data.code);
    db.audit[0].success = false;
    return answer;
  }
  const bans = demoBans({ ok, fail, audit, refused });
  const trusted = demoTrusted({ ok, fail, audit, refused, unconfirmed, bans });
  return [
    ['GET', '/api/crowdsec/status', () => ok({ enabled: db.settings.crowdsec_enabled, answering: true, problem: '' })],
    ...bans.routes,
    ...trusted.routes,
  ];
}
