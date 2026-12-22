// The Server e-mail in the static demo: same fields and messages as
// internal/authelia/email.go and internal/api/server_email.go. Nothing is
// sent: a test succeeds, unless the username contains "wrong".
import { accountName } from './override-caddy-schema.js';

const HOST = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/;
const SENDER = /^[\p{L}\p{N}]([\p{L}\p{M}\p{N} ._()'’&,+!:/#@|-]{0,98}[\p{L}\p{M}\p{N}._()'’&,+!:/#@|-])?$/u;
const ADDRESS = /^[A-Za-z0-9_+.-]+@([A-Za-z0-9-]+\.)+[A-Za-z][A-Za-z0-9-]*$/;

export function emailRoutes({ db, ok, fail, notFound, audit, applied }) {
  const view = () => ok({ email: db.email && { ...db.email } });
  const refuse = (field, why) => ({ err: fail(400, 'invalid', `${field}: ${why}`, { field }) });

  // Returns the account to use, or a field error.
  function read(b) {
    const next = { host: (b.host || '').trim().toLowerCase(), port: b.port, security: b.security, username: (b.username || '').trim(), sender: (b.sender || '').trim(), password_set: true };
    if (!next.host) return refuse('host', 'is required');
    if (!HOST.test(next.host)) return refuse('host', 'must be a fully-qualified name (e.g. app.example.com)');
    if (!(next.port >= 1 && next.port <= 65535)) return refuse('port', 'must be between 1 and 65535');
    if (!['tls', 'starttls'].includes(next.security)) return refuse('security', 'must be "tls" or "starttls"');
    if (!next.username) return refuse('username', 'is required');
    if (accountName(next.username)) return refuse('username', accountName(next.username));
    const named = next.sender.match(/^"?([^"<>]*?)"?\s*<([^<>]+)>$/);
    if (!ADDRESS.test(named ? named[2] : next.sender)) return refuse('sender', 'must be an address like name@example.com or Name <name@example.com>');
    if (named?.[1] && !SENDER.test(named[1])) return refuse('sender', 'must have a name of 1-100 characters: letters, digits, spaces, apostrophes or any of . _ ( ) & , + ! : / # @ | -, starting with a letter or digit');
    if (named?.[1]) next.sender = `"${named[1]}" <${named[2]}>`;
    if (!b.password) {
      if (!db.email) return refuse('password', 'is required');
      if (next.host !== db.email.host) return refuse('password', 'enter the password again: the host changed');
      if (next.port !== db.email.port) return refuse('password', 'enter the password again: the port changed');
    }
    return { next };
  }

  function setNotifier(e) {
    const how = e
      ? `    smtp:\n        address: ${e.security === 'tls' ? 'submissions' : 'smtp'}://${e.host}:${e.port}\n        sender: '${e.sender}'\n        tls:\n            minimum_version: TLS1.2\n        username: ${e.username}\n`
      : '    filesystem:\n        filename: /notifications/notification.txt\n';
    db.configs.authelia = db.configs.authelia.replace(/^notifier:\n(?: .*\n)+/m, () => `notifier:\n    disable_startup_check: true\n${how}`);
  }

  return [
    ['GET', '/api/config/email', view],
    ['PUT', '/api/config/email', (p, b) => {
      const { err, next } = read(b);
      if (err) return err;
      const changes = ['host', 'port', 'security', 'username', 'sender'].filter((k) => next[k] !== db.email?.[k]).map((k) => `${k}: ${db.email?.[k] ?? 'none'} → ${next[k]}`);
      if (b.password) changes.push('password changed');
      if (changes.length) {
        audit('email.settings', '', changes.join('; '));
        db.email = next;
        setNotifier(next);
        applied('Server e-mail changed', ['authelia']);
      }
      return view();
    }],
    ['DELETE', '/api/config/email', () => {
      if (!db.email) return notFound();
      audit('email.remove', db.email.host);
      db.email = null;
      setNotifier(null);
      applied('Server e-mail removed', ['authelia']);
      return view();
    }],
    ['POST', '/api/config/email/test', (p, b) => {
      const { err, next } = read(b);
      if (err) return err;
      const to = db.users.find((u) => u.id === db.session?.user?.id)?.email || db.settings.acme_email;
      const error = next.username.includes('wrong') ? '535 5.7.8 Authentication credentials invalid' : '';
      audit('email.test', to, error);
      db.audit[0].success = !error;
      return ok({ ok: !error, to, error });
    }],
  ];
}
