// What the apps of the demo write in their logs, by image: the words, the times and
// the colours that each of them really has, at the pace it has them. livelogs.js plays
// these scripts. They agree with the sample data (data.js): what is stopped, what
// restarts in a loop, the backup of the night, the devices of the home.
//
//   starts   what it writes when it starts: [ms after the one before, line]
//   stops    what it writes when it is asked to stop
//   gap      ms before it writes again, or a function of (app, time). Without one, it
//            only writes when it starts
//   writes   what it then writes: a line, several, or nothing. A line begins with
//            "stderr: " when it is on the error output, and may hold escape codes
//   past     how long ago, in ms, what is kept of its log began, at most: it wrote so
//            much that the rest has left. With idle, it wrote nothing before that
//            since it started
//   atOnce   how many lines it writes each time, when they are many
//   tries    what it writes each time, when it restarts in a loop, as starts
//   broken   what its new image writes, when the Update of the demo fails
//   audited  what it writes of an entry of the audit log
//
// Each of these takes (app, time in ms). app has: n, a count of its own that starts
// from 0 with the container; number, that of its container in the service; peer(name),
// whether that service of its stack runs; tell(name, line), which makes it write; and
// ran(name, time), whether a container ran at that time.
import { momentAt } from './usage.js';

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;

const two = (n) => String(n).padStart(2, '0');
const three = (n) => String(n).padStart(3, '0');
const clock = (at) => [at.getHours(), at.getMinutes(), at.getSeconds()].map(two).join(':');
const day = (at) => `${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())}`;
// The ways the apps write the time, in the time zone of this browser.
const time = (t) => clock(new Date(t));
const moment = (t, dot = ',') => `${day(new Date(t))} ${time(t)}${dot}${three(new Date(t).getMilliseconds())}`;
const zoned = (t) => {
  const zone = -new Date(t).getTimezoneOffset();
  const [hours, minutes] = [Math.floor(Math.abs(zone) / 60), Math.abs(zone) % 60];
  return `${day(new Date(t))}T${time(t)}${zone < 0 ? '-' : '+'}${two(hours)}:${two(minutes)}`;
};

const between = (from, to) => from + Math.random() * (to - from);
const whole = (from, to) => Math.floor(between(from, to + 1));
const one = (list) => list[Math.floor(Math.random() * list.length)];
const color = (code, text) => `\x1b[${code}m${text}\x1b[0m`;
const [RED, GREEN, YELLOW, BLUE, CYAN] = [31, 32, 33, 34, 36];

// Jellyseerr goes through the library of Jellyfin, page after page: it writes a lot,
// and one film in ten is refused by the site that describes them.
const FILMS = ['Metropolis (1927)', 'Nosferatu (1922)', 'The General (1926)', 'A Trip to the Moon (1902)', 'Safety Last! (1923)', 'The Kid (1921)', 'Sunrise (1927)', 'The Lost World (1925)', 'Häxan (1922)', 'Faust (1926)', 'Greed (1924)'];
const PAGE = 20; // films
const requests = (level, code, part, text) => (app, t) => `${new Date(t).toISOString()} [${level === 'error' ? '\x1b[1m' : ''}${color(code, level)}][${part}]: ${text}`;
const jellyseerr = {
  starts: [[0, requests('info', GREEN, 'Server', 'Starting Jellyseerr version 2.7.3')], [900, requests('info', GREEN, 'Server', 'Server ready on port 5055')], [600, requests('info', GREEN, 'Jellyfin Sync', 'Beginning to process the library: Films')]],
  stops: [requests('info', GREEN, 'Server', 'SIGTERM received, closing')],
  gap: (app) => (app.peer('jellyfin') ? 125 : 5 * SECOND),
  past: 7000 * 125,
  idle: true,
  writes(app, t) {
    if (!app.peer('jellyfin')) return `stderr: ${requests('error', RED, 'Jellyfin API', 'connect ECONNREFUSED http://jellyfin:8096, trying again in 5 s')(app, t)}`;
    if (app.n % PAGE === 0) app.tell('jellyfin', slow(t, `/Items?ParentId=films&StartIndex=${app.n}&Limit=${PAGE}`));
    app.n += 1;
    const film = `Film ${app.n}, ${FILMS[app.n % FILMS.length]}`;
    if (app.n % 10 === 0) return `stderr: ${requests('error', RED, 'TMDB', `${film}: 429 Too Many Requests, trying again later`)(app, t)}`;
    return requests('debug', BLUE, 'Jellyfin Sync', `${film}: ${app.n % 7 ? 'up to date' : 'now available'}`)(app, t);
  },
};

const jellyfinSays = (part, text, level = 'INF') => (app, t) => `[${time(t)}] [${level}] [${whole(4, 60)}] ${part}: ${text}`;
const slow = (t, path) => jellyfinSays('Jellyfin.Api.Middleware.ResponseTimeMiddleware', `Slow HTTP Response from http://jellyfin:8096${path} to 172.20.0.3 in 0:00:00.${whole(500, 950)} with Status Code 200`, 'WRN')(null, t);
const jellyfin = {
  starts: [[0, jellyfinSays('Main', 'Jellyfin version: 10.11.5')], [700, jellyfinSays('Emby.Server.Implementations.AppBase.BaseConfigurationManager', 'Setting cache path: /cache')], [900, jellyfinSays('Main', 'Kestrel is listening on 0.0.0.0')], [400, jellyfinSays('Main', 'Startup complete 0:00:02.0')]],
  stops: [jellyfinSays('Main', 'Received a SIGTERM signal, shutting down')],
  gap: () => between(3, 7) * MINUTE,
  writes: jellyfinSays('Emby.Server.Implementations.ScheduledTasks.TaskManager', 'Clean Transcode Directory Completed after 0 minute(s) and 0 seconds'),
};

const kuma = (part, code, level, text) => (app, t) => `${color(CYAN, zoned(t))} [${part}] ${color(code, level)}: ${text}`;
const uptimeKuma = {
  starts: [[0, kuma('SERVER', GREEN, 'INFO', 'Welcome to Uptime Kuma')], [1200, kuma('DB', GREEN, 'INFO', 'Connected to the database')], [800, kuma('SERVER', GREEN, 'INFO', 'Listening on port 3001')]],
  stops: [kuma('SERVER', GREEN, 'INFO', 'Shutdown requested')],
  gap: MINUTE,
  // It watches a container that is stopped (data.js), and only speaks of what fails.
  writes(app, t) {
    const failed = app.n;
    app.n = app.ran('whoami', t) ? 0 : failed + 1;
    if (app.n) return kuma('MONITOR', YELLOW, 'WARN', `Monitor #4 'whoami': Failing: connect ECONNREFUSED whoami:80 | Interval: 60 seconds | Type: http | Down Count: ${app.n}`)(app, t);
    return failed ? kuma('MONITOR', GREEN, 'INFO', `Monitor #4 'whoami': Successful Response: ${whole(2, 20)} ms | Interval: 60 seconds | Type: http`)(app, t) : null;
  },
};

// It asks every address of the home network, at the level "debug": much more at once
// than a live log shows.
const PORTS = [22, 80, 443];
const OPEN = { 1: [80, 443], 20: [80, 443], 42: [22], 130: [80], 201: [22, 80] };
const probe = {
  starts: [[0, (app, t) => `${time(t)} INFO  asking 192.168.1.0/24 every 30 s, part ${app.number} of 2`]],
  stops: [(app, t) => `${time(t)} INFO  stopping`],
  gap: (app, t) => 30 * SECOND - ((t + (app.number % 2) * 15 * SECOND) % (30 * SECOND)),
  past: 4 * MINUTE,
  atOnce: 382,
  writes(app, t) {
    const from = app.number % 2 ? 1 : 128;
    const hosts = Array.from({ length: 127 }, (_, i) => from + i);
    const lines = hosts.flatMap((host) => PORTS.map((port) => `${time(t)} DEBUG 192.168.1.${host}:${port} ${OPEN[host]?.includes(port) ? color(GREEN, 'open') : 'no answer'}`));
    return [...lines, `${time(t)} INFO  192.168.1.${from} to 192.168.1.${from + 126}: ${hosts.filter((host) => OPEN[host]).length} devices answer`];
  },
};

// Every night at 03:30, as its file says and as the graph of its disk shows (usage.js).
const nextNight = (t) => {
  const at = new Date(t);
  at.setHours(3, 30, 0, 0);
  if (at.getTime() <= t) at.setDate(at.getDate() + 1);
  return at.getTime();
};
const restic = {
  starts: [[0, "Checking configured repository '/mnt/restic' ..."], [2100, 'Repository found.'], [100, 'Scheduling backup job according to cron expression.']],
  // It begins, then is done 38 minutes later.
  gap: (app, t) => (app.n % 2 ? 38 * MINUTE : nextNight(t) - t),
  writes(app, t) {
    app.n += 1;
    if (app.n % 2) return `Starting Backup at ${day(new Date(t))} ${time(t)}`;
    return [`Files: ${whole(4, 40)} new, ${whole(2, 12)} changed, 48210 unmodified`, 'Added to the repository: 7.2 GiB', `snapshot ${Math.random().toString(16).slice(2, 10).padEnd(8, '0')} saved`, `Finished Backup at ${day(new Date(t))} ${time(t)}`];
  },
};

const paperlessSays = (part, text, level = 'INFO') => (app, t) => `[${moment(t)}] [${level}] [${part}] ${text}`;
const paperless = {
  starts: [[0, 'Paperless-ngx docker container starting...'], [500, 'Waiting for PostgreSQL to start...'], [400, 'Connected to PostgreSQL'], [900, 'Applying database migrations...'], [700, '  No migrations to apply.'], [1100, paperlessSays('celery.worker', 'celery@paperless ready.')]],
  stops: [paperlessSays('celery.worker', 'Warm shutdown (MainProcess)', 'WARNING')],
  broken: [[0, 'Paperless-ngx docker container starting...'], [500, 'Applying database migrations...'], [500, 'stderr: django.db.utils.ProgrammingError: column "page_count" of relation "documents_document" already exists'], [100, 'stderr: The migrations failed: Paperless-ngx does not start']],
  gap: (app, t) => 10 * MINUTE - (t % (10 * MINUTE)),
  writes(app, t) {
    const task = `Task paperless_mail.tasks.process_mail_accounts[${Math.random().toString(16).slice(2, 10)}]`;
    return [paperlessSays('celery.worker.strategy', `${task} received`)(app, t), paperlessSays('celery.app.trace', `${task} succeeded in 0.${whole(10, 90)}s: 'No new documents were added.'`)(app, t)];
  },
};

// PostgreSQL writes all of its log on the error output.
const postgresSays = (text) => (app, t) => `stderr: ${moment(t, '.')} [${whole(1, 90)}] LOG:  ${text}`;
const postgres = {
  starts: [[0, postgresSays('starting PostgreSQL 18.1')], [300, postgresSays('listening on IPv4 address "0.0.0.0", port 5432')], [400, postgresSays('database system is ready to accept connections')]],
  stops: [postgresSays('received fast shutdown request'), postgresSays('database system is shut down')],
  gap: 5 * MINUTE,
  writes: (app, t) => [postgresSays('checkpoint starting: time')(app, t), postgresSays(`checkpoint complete: wrote ${whole(3, 90)} buffers (0.1%)`)(app, t)],
};

// The network scanner is turned off, until someone restarts this service.
const scanner = {
  tries: [[0, (app, t) => `${time(t)} looking for the network scanner at 192.168.1.35`], [6 * SECOND, (app, t) => `stderr: ${time(t)} ${color(RED, '192.168.1.35 does not answer (is it turned on?), giving up')}`]],
  starts: [[0, (app, t) => `${time(t)} looking for the network scanner at 192.168.1.35`], [1500, (app, t) => `${time(t)} ${color(GREEN, '192.168.1.35 answers')}, waiting for paper`]],
  gap: () => between(20, 60) * SECOND,
  writes: (app, t) => `${time(t)} ${whole(1, 6)} pages scanned, given to Paperless`,
};

const homeAssistantSays = (level, code, part, text) => (app, t) => color(code, `${moment(t, '.')} ${level} (MainThread) [homeassistant.${part}] ${text}`);
const homeAssistant = {
  starts: [[0, homeAssistantSays('INFO', GREEN, 'bootstrap', 'Starting Home Assistant 2026.12.3')], [1200, homeAssistantSays('INFO', GREEN, 'components.http', 'Now listening on port 8123')], [600, homeAssistantSays('INFO', GREEN, 'core', 'Home Assistant initialized')]],
  stops: [homeAssistantSays('INFO', GREEN, 'core', 'Stopping Home Assistant')],
  gap: () => between(2, 5) * SECOND,
  past: 2 * HOUR,
  writes(app, t) {
    app.n += 1;
    if (app.n % 15 === 0) return `stderr: ${homeAssistantSays('WARNING', YELLOW, 'components.sensor', 'Updating the sensor of the garage took longer than the scheduled 10 seconds')(app, t)}`;
    const [room, degrees] = one([['living_room', 21], ['kitchen', 20], ['bedroom', 18], ['garage', 9]]);
    return homeAssistantSays('INFO', GREEN, 'components.mqtt', `sensor.${room}_temperature is now ${degrees}.${whole(0, 9)} °C`)(app, t);
  },
};

// It sorts photos on Sundays (usage.js).
const photos = {
  starts: [[0, (app, t) => `${time(t)} INFO  worker ready, 4 threads`]],
  stops: [(app, t) => `${time(t)} INFO  worker stopping`],
  gap: () => between(20, 50) * SECOND,
  past: 24 * HOUR,
  writes: (app, t) => `${time(t)} INFO  ${momentAt(t / SECOND, 10).photos ? `IMG_${whole(1000, 9999)}.jpg sorted in ${whole(180, 900)} ms` : 'no new photo'}`,
};

// Marineris's own components.
const json = (level, msg, more) => (app, t) => JSON.stringify({ time: zoned(t), level, msg, ...more });
const marineris = {
  starts: [[0, json('INFO', 'data directory ready', { dir: '/data' })], [900, json('INFO', 'configuration applied')], [300, json('WARN', 'Override suspended: the Proxy & SSO page says why', { component: 'authelia', after: 'startup' })], [100, json('INFO', 'listening', { addr: ':8080' })]],
  stops: [json('INFO', 'stopped')],
  audited: ({ actor, ip, action, target, success }) => json('INFO', 'audit', { actor, ip, action, target, success }),
};
const caddySays = (what) => (app, t) => JSON.stringify({ level: 'info', ts: t / SECOND, ...what });
const caddy = {
  starts: [[0, caddySays({ msg: 'using config from file', file: '/config/caddy.json' })], [500, caddySays({ msg: 'serving initial configuration' })]],
  stops: [caddySays({ msg: 'shutting down apps, then terminating', signal: 'SIGTERM' })],
  gap: 30 * SECOND,
  past: 12 * HOUR,
  writes: caddySays({ logger: 'admin.api', msg: 'received request', method: 'GET', host: 'caddy:2019', uri: '/config/' }),
};
const logfmt = (level, msg) => (app, t) => `time="${zoned(t)}" level=${level} msg=${JSON.stringify(msg)}`;
const authelia = {
  starts: [[0, logfmt('info', 'Authelia v4.39.28 is starting')], [800, logfmt('info', 'Startup complete')], [100, logfmt('info', 'Listening for non-TLS connections on [::]:9091 path /')]],
  stops: [logfmt('info', 'Shutdown initiated')],
  gap: () => between(1, 6) * MINUTE,
  writes: (app, t) => logfmt('info', `Access to https://${one(['media', 'status', 'nas'])}.mars.example/ (method GET) is not authorized to user <anonymous>, responding with status code 302 with location redirect to https://auth.mars.example/`)(app, t),
};
const crowdsec = {
  starts: [[0, logfmt('info', 'Loading CrowdSec v1.8.1')], [1400, logfmt('info', 'CrowdSec Local API listening on [::]:8080')]],
  stops: [logfmt('warning', 'SIGTERM received, shutting down')],
  gap: 15 * SECOND,
  past: 6 * HOUR,
  writes: (app, t) => logfmt('info', `172.21.0.4 - "GET /v1/decisions/stream HTTP/1.1" 200 ${whole(1, 9)}ms "caddy-cs-bouncer"`)(app, t),
};
const socketProxy = {
  starts: [[0, logfmt('INFO', 'starting socket-proxy')], [50, logfmt('INFO', 'socket-proxy running and listening...')]],
};

// It reads the music of the NAS every hour.
const navidromeSays = (level, msg, more = '') => (app, t) => `${logfmt(level, msg)(app, t)}${more}`;
const navidrome = {
  starts: [[0, navidromeSays('info', 'Starting Navidrome')], [600, navidromeSays('info', 'Found music library', ' path=/music')], [200, navidromeSays('info', 'Navidrome server is ready!', ' address="0.0.0.0:4533"')]],
  stops: [navidromeSays('info', 'Shutting down HTTP server')],
  gap: HOUR,
  writes: (app, t) => [navidromeSays('info', 'Scanner: Starting scan')(app, t), navidromeSays('info', 'Scanner: Finished scanning all libraries', ` duration=${whole(2, 9)}.${whole(1, 9)}s`)(app, t)],
};
const audiobookshelfSays = (part, text) => (app, t) => `[${moment(t, '.')}] INFO: [${part}] ${text}`;
const audiobookshelf = {
  starts: [[0, audiobookshelfSays('Server', '=== Starting Server ===')], [900, audiobookshelfSays('Watcher', 'Watching the library "Audiobooks" at /audiobooks')], [300, audiobookshelfSays('Server', 'Listening on port :80')]],
  stops: [audiobookshelfSays('Server', 'SIGTERM received, closing')],
  gap: () => between(20, 90) * MINUTE,
  writes: audiobookshelfSays('PlaybackSessionManager', 'Progress saved for 1 listener'),
};
const frigateSays = (part, text) => (app, t) => `[${day(new Date(t))} ${time(t)}] ${part.padEnd(30)} INFO    : ${text}`;
const frigate = {
  starts: [[0, frigateSays('frigate.app', 'Starting Frigate (0.16.3)')], [900, frigateSays('frigate.app', 'Recordings are kept in /media/frigate/recordings')], [700, frigateSays('frigate.video', 'garden: reading the images of the camera')]],
  stops: [frigateSays('frigate.app', 'Stopping...')],
  gap: () => between(5, 40) * MINUTE,
  writes: frigateSays('frigate.record.maintainer', 'garden: a film was added to the recordings'),
};

// Any other image: a small web server.
const other = {
  starts: [[0, (app, t) => `${moment(t, '.')} INFO  listening on port 8080`]],
  stops: [(app, t) => `${moment(t, '.')} INFO  stopping`],
  broken: [[0, (app, t) => `stderr: ${moment(t, '.')} ERROR the configuration cannot be read`]],
  gap: () => between(4, 12) * SECOND,
  past: HOUR,
  writes: (app, t) => `${moment(t, '.')} INFO  GET / 200 ${whole(1, 30)} ms`,
};

const SCRIPTS = {
  'jellyfin/jellyfin': jellyfin, 'fallenbagel/jellyseerr': jellyseerr, 'louislam/uptime-kuma': uptimeKuma, 'ghcr.io/mars-example/lan-probe': probe,
  'mazzolino/restic': restic, 'ghcr.io/paperless-ngx/paperless-ngx': paperless, postgres, 'ghcr.io/mars-example/scanner': scanner,
  'deluan/navidrome': navidrome, 'ghcr.io/advplyr/audiobookshelf': audiobookshelf, 'ghcr.io/blakeblackshear/frigate': frigate,
  'ghcr.io/home-assistant/home-assistant': homeAssistant, 'ghcr.io/mars-example/photos': photos,
  'traefik/whoami': { starts: [[0, (app, t) => `${day(new Date(t)).replaceAll('-', '/')} ${time(t)} Starting up on port 80`]] },
  'ghcr.io/photonring/marineris': marineris, 'ghcr.io/photonring/marineris-caddy': caddy, 'authelia/authelia': authelia,
  'crowdsecurity/crowdsec': crowdsec, 'wollomatic/socket-proxy': socketProxy,
};

export const scriptOf = (image) => SCRIPTS[image.replace(/@.*$/, '').replace(/:[^/:]*$/, '')] ?? other;
