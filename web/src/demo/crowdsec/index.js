// CrowdSec in the static demo: the answers of internal/api/crowdsec.go, from
// sample data. One module per part of the page; each takes what it needs of
// the others.
import { demoBanAdd } from './ban.js';
import { demoBans } from './bans.js';
import { demoDetections } from './detections.js';
import { COMMUNITY_COUNT, demoSearch } from './search.js';
import { demoSharing } from './sharing.js';
import { demoSwitch } from './switch.js';
import { demoTrusted } from './trusted.js';

const VISITOR = '203.0.113.24';
// Never banned either: a list made with cscli.
const elsewhere = [{ name: 'uptime-monitor', items: ['192.0.2.200'] }];

export function crowdsec({ db, ok, fail, audit, applied, unconfirmed }) {
  // A refusal, in the audit log too.
  function refused(action, target, answer) {
    audit(action, target, answer.data.code);
    db.audit[0].success = false;
    return answer;
  }
  const bans = demoBans({ ok, fail, audit, refused, listedBy: (where) => search.listedBy(where) });
  const search = demoSearch({ ok, fail, bans, trusted: () => trusted.applied() });
  const trusted = demoTrusted({ ok, fail, audit, refused, unconfirmed, bans, visitor: VISITOR, elsewhere });
  const ban = demoBanAdd({ bans, visitor: VISITOR, trusted: trusted.current, elsewhere: () => elsewhere, ok, fail, audit, refused });
  const sharing = demoSharing({ ok, fail, audit, refused });
  const onOff = demoSwitch({ db, ok, fail, audit, applied, unconfirmed });
  const routes = [
    ['GET', '/api/crowdsec/status', () => ok({ enabled: db.settings.crowdsec_enabled, answering: true, problem: '', community_count: COMMUNITY_COUNT, ...sharing.view() })],
    ...onOff.routes,
    ...sharing.routes,
    ...bans.routes,
    ...search.routes,
    ...ban.routes,
    ...demoDetections({ db, ok, fail }).routes,
    ...trusted.routes,
  ];
  return { routes, refusedInSettings: onOff.refusedInSettings };
}
