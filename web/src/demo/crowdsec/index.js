// CrowdSec in the static demo: the answers of internal/api/crowdsec.go, from
// sample data. One module per part of the page; each takes what it needs of
// the others.
import { demoBans } from './bans.js';
import { COMMUNITY_COUNT, demoSearch } from './search.js';

export function crowdsecRoutes({ db, ok, fail, audit }) {
  // A refusal, in the audit log too.
  function refused(action, target, answer) {
    audit(action, target, answer.data.code);
    db.audit[0].success = false;
    return answer;
  }
  const bans = demoBans({ ok, fail, audit, refused });
  const search = demoSearch({ ok, fail, bans });
  return [
    ['GET', '/api/crowdsec/status', () => ok({ enabled: db.settings.crowdsec_enabled, answering: true, problem: '', community_count: COMMUNITY_COUNT })],
    ...bans.routes,
    ...search.routes,
  ];
}
