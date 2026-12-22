// CrowdSec in the static demo: the answers of internal/api/crowdsec.go, from
// sample data. One module per part of the page; each takes what it needs of
// the others.
import { demoBans } from './bans.js';
import { COMMUNITY_COUNT, demoSearch } from './search.js';
import { demoSwitch } from './switch.js';

export function crowdsec({ db, ok, fail, audit, applied, unconfirmed }) {
  // A refusal, in the audit log too.
  function refused(action, target, answer) {
    audit(action, target, answer.data.code);
    db.audit[0].success = false;
    return answer;
  }
  const bans = demoBans({ ok, fail, audit, refused });
  const search = demoSearch({ ok, fail, bans });
  const onOff = demoSwitch({ db, ok, fail, audit, applied, unconfirmed });
  const routes = [
    ['GET', '/api/crowdsec/status', () => ok({ enabled: db.settings.crowdsec_enabled, answering: true, problem: '', community_count: COMMUNITY_COUNT })],
    ...onOff.routes,
    ...bans.routes,
    ...search.routes,
  ];
  return { routes, refusedInSettings: onOff.refusedInSettings };
}
