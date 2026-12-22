// CrowdSec in the static demo: the answers of internal/api/crowdsec.go, from
// sample data. One module per part of the page; each takes what it needs of
// the others.
import { demoBanAdd } from './ban.js';
import { demoBans } from './bans.js';
import { demoDetections } from './detections.js';
import { COMMUNITY_COUNT, demoSearch } from './search.js';
import { demoSwitch } from './switch.js';

const VISITOR = '203.0.113.24';
// Never banned: the Trusted addresses, and a list made with cscli.
const trusted = [{ address: '192.0.2.32/28' }];
const elsewhere = [{ name: 'uptime-monitor', items: ['192.0.2.200'] }];

export function crowdsec({ db, ok, fail, audit, applied, unconfirmed }) {
  // A refusal, in the audit log too.
  function refused(action, target, answer) {
    audit(action, target, answer.data.code);
    db.audit[0].success = false;
    return answer;
  }
  const bans = demoBans({ ok, fail, audit, refused });
  const search = demoSearch({ ok, fail, bans });
  const ban = demoBanAdd({ bans, visitor: VISITOR, trusted: () => trusted, elsewhere: () => elsewhere, ok, fail, audit, refused });
  const onOff = demoSwitch({ db, ok, fail, audit, applied, unconfirmed });
  const routes = [
    ['GET', '/api/crowdsec/status', () => ok({ enabled: db.settings.crowdsec_enabled, answering: true, problem: '', community_count: COMMUNITY_COUNT })],
    ...onOff.routes,
    ...bans.routes,
    ...search.routes,
    ...ban.routes,
    ...demoDetections({ db, ok, fail }).routes,
  ];
  return { routes, refusedInSettings: onOff.refusedInSettings };
}
