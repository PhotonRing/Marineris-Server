// Sample data of the static demo: a small home server. The shapes are those
// of the real API (recorded from a running Marineris); dates are relative to
// the moment the page loads.
import providers from './providers.json';
import configs from './configs.json';
import oidcPresets from '../../../internal/api/oidc_presets.json';
import { SAMPLE } from './override-caddy.js';
import { images } from './updatecheck.js';
import { backupFullSince } from './usage.js';

// The newest released version (CHANGELOG.md), set by vite.config.js.
const VERSION = __MARINERIS_DEMO_VERSION__;

// The version after it, which the demo announces. It may not exist yet: the links
// lead to the list of releases and to the present runbook.
const PROJECT = 'https://github.com/PhotonRing/Marineris-Server';
const NEW_VERSION = {
  installed: VERSION, version: VERSION.replace(/\d+$/, (patch) => +patch + 1),
  release_notes: `${PROJECT}/releases`, upgrade_runbook: `${PROJECT}/blob/main/docs/runbooks/upgrade.md`,
};

const AUTHELIA = {
  inactivity: 1800, expiration: 43200, remember_me: 0, ban_retries: 5, ban_window: 600, ban_time: 1800,
  password_min_length: 12, password_min_score: 0,
};
const TOTP = 'totp:\n  issuer: Mars server\n  skew: 3\n';
// What a version was made from: its component's Override and the Authelia settings.
const inputs = (text = '', suspended = false, settings = {}) => ({ override: text ? { text, suspended } : null, authelia: { ...AUTHELIA, ...settings } });

const ZONE = 'Europe/Paris';
const now = Date.now();
const ago = (minutes) => new Date(now - minutes * 60000).toISOString();
const unix = (minutes) => Math.floor((now - minutes * 60000) / 1000);
// So many days ago at an hour of the server's time zone, in minutes from now.
const at = (days, time) => {
  const wanted = `${new Date(now - days * 86400000).toLocaleDateString('sv', { timeZone: ZONE })} ${time}`;
  const utc = Date.parse(`${wanted.replace(' ', 'T')}:00Z`);
  const shown = Date.parse(`${new Date(utc).toLocaleString('sv', { timeZone: ZONE }).replace(' ', 'T')}Z`);
  return (now - (2 * utc - shown)) / 60000;
};
const id = (n) => n.toString(16).padStart(8, '0').repeat(8);

// When what the Alerts tell of happened, in minutes from now.
const LOOPS = 131; // the scanner of the documents
const BACKUP_FULL = (now / 1000 - backupFullSince(90, now / 1000)) / 60;
const PLEX_GONE = 3 * 1440;
const SERVER_STARTED = 3 * 1440 + 4 * 60; // it was off for 110 minutes (measurements.js)
const RENEWED = at(27, '19:12');
const FAILED_MEDIA = at(21, '04:05');
const FAILED_WIKI = at(62, '04:07');
const RETURNED = unix(296); // Paperless-ngx, and the scanner with it, after the Update that failed

// Sample app icons drawn here, so that the demo loads nothing from elsewhere.
const svg = (body) => 'data:image/svg+xml,' + encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">${body}</svg>`);
const MEDIA_ICON = svg('<rect width="64" height="64" rx="14" fill="#5b3fd1"/><path d="M25 19v26l21-13z" fill="#fff"/>');
const REQUESTS_ICON = svg('<rect width="64" height="64" rx="14" fill="#c2410c"/><circle cx="28" cy="28" r="12" fill="none" stroke="#fff" stroke-width="5"/><path d="M37 37l12 12" stroke="#fff" stroke-width="6" stroke-linecap="round"/>');
const MONITOR_ICON = svg('<rect width="64" height="64" rx="14" fill="#1f9d63"/><path d="M10 34h11l5-12 8 22 6-14 4 4h10" fill="none" stroke="#fff" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/>');
const MUSIC_ICON = svg('<rect width="64" height="64" rx="14" fill="#0e7490"/><path d="M25 45V20l22-4v24" fill="none" stroke="#fff" stroke-width="5" stroke-linejoin="round"/><circle cx="20" cy="45" r="6" fill="#fff"/><circle cx="42" cy="40" r="6" fill="#fff"/>');
const CAMERAS_ICON = svg('<rect width="64" height="64" rx="14" fill="#475569"/><rect x="12" y="21" width="28" height="22" rx="5" fill="#fff"/><path d="M42 30l10-6v16l-10-6z" fill="#fff"/>');
const BLOG_ICON = svg('<rect width="64" height="64" rx="14" fill="#2563a8"/><path d="M18 20h28M18 32h28M18 44h16" stroke="#fff" stroke-width="5" stroke-linecap="round"/>');

function container(n, name, image, extra = {}) {
  return {
    id: id(n),
    name,
    image,
    state: 'running',
    status: 'Up 3 days',
    health: 'none',
    created: unix(4400 + n * 7),
    runs: `${image} today`, // the digest of its image (updatecheck.js)
    ports: [],
    stack: '',
    networks: [],
    system: false,
    routable: false,
    ...extra,
  };
}

// The Network shares: a NAS that answers, and a recorder that does not (shareerrors.js).
// The folder of the audiobooks was corrected in the file, and Docker has the former one.
const shareOf = (type, o, device) => ({ type, o, device });
const SONGS = (password) => shareOf('cifs', `username=music,password=${password},uid=1000,gid=1000,ro,nosuid,nodev`, '//192.168.1.20/music');
const AUDIOBOOKS = (folder) => shareOf('nfs', 'addr=192.168.1.20,nfsvers=4,nosuid,nodev', `:${folder}`);
const RECORDINGS = shareOf('nfs', 'addr=192.0.2.30,nfsvers=4,nosuid,nodev', ':/recordings');
const INVENTED = 'not-a-real-password';
const declared = (name, { type, o, device }) => `  ${name}:\n    driver: local\n    driver_opts:\n      type: ${type}\n      o: "${o}"\n      device: "${device}"\n`;
const MUSIC = `# Music and audiobooks, which are on the NAS.
services:
  navidrome:
    image: deluan/navidrome:0.58.5
    restart: unless-stopped
    user: "1000:1000"
    mem_limit: 512m
    environment:
      ND_SCANNER_SCHEDULE: "@every 1h"
    volumes:
      - data:/data
      - songs:/music
      - audiobooks:/audiobooks:ro
      # "z" is for SELinux
      - /srv/playlists:/playlists:ro,z
      - type: tmpfs
        target: /tmp
        tmpfs:
          size: 64m
          mode: 01777
  audiobookshelf:
    image: ghcr.io/advplyr/audiobookshelf:2.30.0
    restart: unless-stopped
    volumes:
      - library:/config
      - audiobooks:/audiobooks
volumes:
  data: {}
  library: {}
${declared('songs', SONGS('${SONGS_PASSWORD}'))}${declared('audiobooks', AUDIOBOOKS('/volume1/books/audiobooks'))}`;
const CAMERAS = `# The cameras of the garden. The films go to the recorder, in the garage.
services:
  frigate:
    image: ghcr.io/blakeblackshear/frigate:0.16.3
    restart: unless-stopped
    mem_limit: 1g
    volumes:
      - config:/config
      - recordings:/media/frigate
    tmpfs:
      - /tmp/cache:size=256m
volumes:
  config: {}
${declared('recordings', RECORDINGS)}`;

const PINNED_IMAGE = `postgres@sha256:${'3b7a9c51'.repeat(8)}`;

const FAILED_UPDATE = {
  return: false, outcome: 'returned', services: ['paperless'], updated: ['paperless'], failure: { service: 'paperless', reason: 'its healthcheck fails' },
  actor: 'Marineris', automatic: true, started_at: ago(299), ended_at: ago(296),
};

export function seed() {
  const admin = { id: 1, username: 'admin', display_name: 'admin', email: 'admin@mars.example', disabled: false, groups: ['admins'], created_at: ago(220000), updated_at: ago(220000) };
  const containers = [
    container(1, 'marineris', `ghcr.io/photonring/marineris:${VERSION}`, { health: 'healthy', status: 'Up 38 minutes (healthy)', ports: [8080, 8081], stack: 'marineris', service: 'marineris', networks: ['marineris_auth', 'marineris_crowdsec', 'marineris_docker-api', 'marineris_outbound', 'marineris_ui'], system: true }),
    container(2, 'marineris-caddy', `ghcr.io/photonring/marineris-caddy:${VERSION}`, { ports: [80, 443, 2019], stack: 'marineris', service: 'caddy', networks: ['marineris-apps', 'marineris_auth', 'marineris_crowdsec', 'marineris_edge', 'marineris_ui'], system: true }),
    container(3, 'marineris-authelia', 'authelia/authelia:4.39.28', { health: 'healthy', status: 'Up 3 days (healthy)', ports: [9091], stack: 'marineris', service: 'authelia', networks: ['marineris_auth'], system: true }),
    container(4, 'marineris-crowdsec', 'crowdsecurity/crowdsec:v1.8.1', { ports: [6060, 8080], stack: 'marineris', service: 'crowdsec', networks: ['marineris_crowdsec'], system: true }),
    container(5, 'marineris-socket-proxy', 'wollomatic/socket-proxy:1', { ports: [2375], stack: 'marineris', service: 'socket-proxy', networks: ['marineris_docker-api'], system: true }),
    container(6, 'jellyfin', 'jellyfin/jellyfin:10.11', { runs: 'jellyfin of last week', status: 'Up 3 days', ports: [8096, 8920], stack: 'media', service: 'jellyfin', networks: ['marineris-apps', 'media_default'], routable: true }),
    container(9, 'jellyseerr', 'fallenbagel/jellyseerr:2', { status: 'Up 3 days', ports: [5055], stack: 'media', service: 'jellyseerr', networks: ['media_default'] }),
    container(7, 'uptime-kuma', 'louislam/uptime-kuma:2', { health: 'healthy', status: 'Up 3 days (healthy)', ports: [3001], stack: 'monitoring', service: 'uptime-kuma', networks: ['marineris-apps', 'monitoring_default'], routable: true }),
    container(17, 'devices-probe-1', 'ghcr.io/mars-example/lan-probe:1', { stack: 'devices', service: 'probe', networks: ['devices_default'] }),
    container(18, 'devices-probe-2', 'ghcr.io/mars-example/lan-probe:1', { stack: 'devices', service: 'probe', networks: ['devices_default'] }),
    container(10, 'backup-restic-1', 'mazzolino/restic:1.8', { status: 'Up 3 days', stack: 'backup', service: 'restic', networks: ['backup_default'] }),
    container(11, 'documents-paperless-1', 'ghcr.io/paperless-ngx/paperless-ngx:2.20', { health: 'healthy', status: 'Up 4 hours (healthy)', created: RETURNED, ports: [8000], stack: 'documents', service: 'paperless', networks: ['documents_default'] }),
    container(12, 'documents-database-1', PINNED_IMAGE, { status: 'Up 3 days', ports: [5432], stack: 'documents', service: 'database', networks: ['documents_default'] }),
    container(13, 'documents-scanner-1', 'ghcr.io/mars-example/scanner:3', { state: 'restarting', status: 'Restarting (1) 25 seconds ago', created: RETURNED, stack: 'documents', service: 'scanner' }),
    container(19, 'music-navidrome-1', 'deluan/navidrome:0.58.5', { ports: [4533], stack: 'music', service: 'navidrome', networks: ['music_default'] }),
    container(20, 'music-audiobookshelf-1', 'ghcr.io/advplyr/audiobookshelf:2.30.0', { ports: [80], stack: 'music', service: 'audiobookshelf', networks: ['music_default'] }),
    // The recorder was off when the server started: Docker tried once.
    container(21, 'cameras-frigate-1', 'ghcr.io/blakeblackshear/frigate:0.16.3', {
      state: 'exited', status: 'Exited (0) 3 days ago', created: unix(41000), stack: 'cameras', service: 'frigate', networks: ['cameras_default'],
      unmounted: { volume: 'cameras_recordings', at: ago(SERVER_STARTED - 3) },
    }),
    // Made outside Marineris: by hand on the server's network, and by a Compose
    // project with two containers for one service.
    container(14, 'home-assistant', 'ghcr.io/home-assistant/home-assistant:2026.12', { status: 'Up 3 days', network_mode: 'host' }),
    container(15, 'photos-worker-1', 'ghcr.io/mars-example/photos:5', { status: 'Up 3 days', stack: 'photos', service: 'worker', networks: ['photos_default'] }),
    container(16, 'photos-worker-2', 'ghcr.io/mars-example/photos:5', { status: 'Up 3 days', stack: 'photos', service: 'worker', networks: ['photos_default'] }),
    container(8, 'whoami', 'traefik/whoami:v1.11', { state: 'exited', status: 'Exited (0) 5 hours ago', ports: [80], networks: ['marineris-apps'], routable: true }),
  ];
  // Group ids as the server gives them (admins and proxy-admins first).
  const groupIds = { admins: 1, 'proxy-admins': 2, family: 3, friends: 4 };
  const allow = (...groups) => ({ groups: groups.map((name) => ({ id: groupIds[name], name })), users: [] });
  const lea = { id: 2, username: 'lea', display_name: 'Léa' };
  const route = (rid, name, host, kind, target, auth, hub, minutes, allowList = allow()) => ({
    id: rid, name, host, path_prefix: '', kind, target, auth, allow_list: allowList, rate_limit: null, enabled: true,
    created_at: ago(minutes), updated_at: ago(minutes), hub: { has_icon: false, icon_link: '', ...hub },
  });
  const routes = [
    route(1, 'jellyfin', 'media.mars.example', 'container', { container: 'jellyfin', port: 8096 }, 'restricted', { visibility: 'users', title: 'Jellyfin', subtitle: 'Films and series' }, 145000, allow('admins', 'family')),
    route(2, 'status', 'status.mars.example', 'container', { container: 'uptime-kuma', port: 3001 }, 'authelia', { visibility: 'users', title: 'Uptime Kuma', subtitle: 'Service monitoring' }, 140000),
    route(3, 'nas', 'nas.mars.example', 'external', { url: 'http://192.168.1.20:5000' }, 'restricted', { visibility: 'users', title: 'NAS', subtitle: 'Synology DSM on the LAN' }, 100000, { ...allow('admins'), users: [lea] }),
    route(4, 'docs', 'docs.valles.example', 'static', { folder: 'docs' }, 'none', { visibility: 'everyone', title: 'Documentation', subtitle: 'Static site' }, 75000),
    route(5, 'blog', 'blog.mars.example', 'static', { folder: 'blog' }, 'none', { visibility: 'everyone', title: 'Blog', subtitle: 'News of the family', has_icon: true }, 50000),
    // Open to anyone who has its address, and not announced to them.
    route(6, 'share', 'share.mars.example', 'external', { url: 'http://192.168.1.20:5001' }, 'none', { visibility: 'users', title: 'File sharing', subtitle: 'Links sent to friends' }, 47500),
  ];
  return {
    meta: { listener: 'edge', name: 'Marineris', setup_complete: true, ui_host: 'mars.example' },
    version: `${VERSION} (demo)`,
    newVersion: NEW_VERSION, // null once hidden
    user: admin,
    // The Users page (admin is the Owner).
    // Marc has Léa's e-mail: both are flagged.
    users: [
      admin,
      { id: 2, username: 'lea', display_name: 'Léa', email: 'lea@mars.example', disabled: false, groups: ['family'], created_at: ago(150000), updated_at: ago(150000) },
      { id: 3, username: 'marc', display_name: 'Marc', email: 'Lea@mars.example', disabled: true, groups: ['friends'], created_at: ago(60000), updated_at: ago(600) },
    ],
    groupNames: ['family', 'friends'],
    groupIds,
    session: {
      auth_at: ago(5), csrf_token: 'demo', expires_at: new Date(now + 12 * 3600000).toISOString(),
      method: 'passkey', step_up_ok: true, user: admin,
      rights: { administrator: true, proxy_admin: false, owner: true },
      password_policy: { min_length: 12, min_score: 0 },
      alert_emails: true,
    },
    authelia: { ...AUTHELIA },
    email: null, // no Server e-mail
    // By component: { text, updated_by, updated_at }, and suspended (why) for a Suspended Override.
    overrides: {
      caddy: { text: SAMPLE, updated_by: 'admin', updated_at: ago(70000) },
      authelia: { text: TOTP, updated_by: 'admin', updated_at: ago(65000), suspended: 'totp.skew: must be a number between 0 and 2' },
    },
    settings: {
      setup_complete: true, acme_email: 'admin@mars.example', acme_staging: false, acme_directory: '', acme_trusted_root_file: '',
      dns_resolvers: null, dns_propagation_timeout: '2m', ui_host: 'mars.example', ui_protect_with_authelia: true, auth_subdomain: 'auth',
      home_page: 'hub', hub_title: 'Marineris', hub_widgets: ['clock', 'cpu', 'memory', 'disk', 'network', 'uptime'], hub_background: true, hub_open_to_visitors: true,
      crowdsec_enabled: true, default_rate_limit: { events: 0, window: '' }, login_rate_limit: { events: 20, window: '1m' },
      update_check_enabled: true, update_check_time: '04:00', update_check_zone: ZONE,
    },
    providers,
    profiles: [
      {
        id: 1, name: 'OVH personal', provider: 'ovh', created_at: ago(150000), updated_at: ago(150000),
        last_test_at: ago(RENEWED + 4), last_test_ok: true, last_test_msg: '✓ create TXT _marineris-check.mars.example\n✓ read back through DNS\n✓ delete TXT',
        config: { application_key: 'demo-application-key', application_secret: { set: true }, consumer_key: { set: true }, endpoint: 'ovh-eu' },
        domains: ['mars.example'],
      },
      { // Kept for the next domain: never tested, which is a Suggestion.
        id: 2, name: 'Cloudflare', provider: 'cloudflare', created_at: ago(79000), updated_at: ago(79000),
        last_test_at: null, last_test_ok: null, last_test_msg: '',
        config: { api_token: { set: true } }, domains: [],
      },
    ],
    domains: [
      { id: 1, name: 'mars.example', dns_profile_id: 1, wildcard: true, created_at: ago(149750), updated_at: ago(149750) },
      { id: 2, name: 'valles.example', dns_profile_id: null, wildcard: false, created_at: ago(80000), updated_at: ago(80000) },
    ],
    oidcPresets, // the server's own
    oidcClients: [
      {
        id: 1, client_id: 'immich', name: 'Immich', domain_id: 1, auth: 'restricted', allow_list: { ...allow('family'), users: [{ id: 1, username: 'admin', display_name: 'admin' }] }, enabled: true, created_at: ago(60000), updated_at: ago(60000),
        callback_addresses: ['https://photos.mars.example/auth/login', 'https://photos.mars.example/user-settings', 'app.immich:///oauth-callback'],
        public: false, preset: 'immich', pkce: true, id_token_claims: false, refresh_tokens: false, secret_method: 'client_secret_post',
      },
      {
        id: 2, client_id: 'grafana', name: 'Grafana', domain_id: 2, auth: 'authelia', allow_list: allow(), enabled: false, created_at: ago(700), updated_at: ago(650),
        callback_addresses: ['https://grafana.valles.example/login/generic_oauth'],
        public: false, preset: 'grafana', pkce: true, id_token_claims: false, refresh_tokens: false, secret_method: 'client_secret_basic',
      },
    ],
    routes,
    sampleRoutes: routes.filter((r) => r.id <= 4).map(({ host, path_prefix }) => ({ host, path_prefix })), // those of configs.caddy
    // Services own their icons; the routes to them follow (no copy).
    serviceIcons: new Map([
      ['media/jellyfin', MEDIA_ICON],
      ['media/jellyseerr', REQUESTS_ICON],
      ['monitoring/uptime-kuma', MONITOR_ICON],
      ['music/navidrome', MUSIC_ICON],
      ['cameras/frigate', CAMERAS_ICON],
    ]),
    icons: new Map([[5, BLOG_ICON]]), // routes' own icons
    containers,
    // Ran until then: a service removed from its stack, one that restarts in a loop,
    // a container that stopped, and a service that did not start with the server.
    before: [{ stack: 'media', name: 'plex', until: now - PLEX_GONE * 60000 }, { stack: 'documents', name: 'scanner', until: now - LOOPS * 60000 }, { stack: '', name: 'whoami', until: now - 5 * 3600000 }, { stack: 'cameras', name: 'frigate', until: now - (SERVER_STARTED + 110) * 60000 }],
    // Those that started again since they were created.
    restarted: { marineris: now - 38 * 60000 },
    stacks: [
      {
        name: 'media', acceptances: [], created_at: ago(155000), updated_at: ago(PLEX_GONE + 1), deployed_at: ago(PLEX_GONE), env: 'TZ=Europe/Paris\n',
        compose: '# Films and series, and a request page for the family.\nservices:\n  jellyfin:\n    image: jellyfin/jellyfin:10.11\n    container_name: jellyfin\n    restart: unless-stopped\n    mem_limit: 1g\n    environment:\n      TZ: ${TZ}\n      JELLYFIN_PublishedServerUrl: "https://media.mars.example"\n    volumes:\n      - config:/config\n      - /srv/media:/media:ro\n    networks:\n      - default\n      - apps\n    labels:\n      io.marineris.main: "true"\n  jellyseerr:\n    image: fallenbagel/jellyseerr:2\n    container_name: jellyseerr\n    restart: unless-stopped\n    environment:\n      TZ: ${TZ}\n      LOG_LEVEL: debug\n    volumes:\n      - requests:/app/config\nvolumes:\n  config: {}\n  requests: {}\nnetworks:\n  apps:\n    external: true\n    name: marineris-apps\n',
      },
      {
        name: 'monitoring', acceptances: [], created_at: ago(142500), updated_at: ago(142500), deployed_at: ago(142000), env: '',
        compose: 'services:\n  uptime-kuma:\n    image: louislam/uptime-kuma:2\n    container_name: uptime-kuma\n    restart: unless-stopped\n    mem_limit: 512m\n    volumes:\n      - data:/app/data\n    networks:\n      - default\n      - apps\nvolumes:\n  data: {}\nnetworks:\n  apps:\n    external: true\n    name: marineris-apps\n',
      },
      {
        // A service with two containers, which write a lot.
        name: 'devices', acceptances: [], created_at: ago(142100), updated_at: ago(142100), deployed_at: ago(142100), env: '',
        compose: '# Which devices of the home answer. Each container asks half of them.\nservices:\n  probe:\n    image: ghcr.io/mars-example/lan-probe:1\n    restart: unless-stopped\n    deploy:\n      replicas: 2\n    environment:\n      LOG_LEVEL: debug\n',
      },
      {
        // Deployed, and refused as it is: volumes_from. The Automatic updates skip it.
        name: 'backup', acceptances: [], automatic: { restic: false }, created_at: ago(141500), updated_at: ago(141500), deployed_at: ago(141250), env: '',
        compose: '# Saves the data of Jellyfin every night.\nservices:\n  restic:\n    image: mazzolino/restic:1.8\n    restart: unless-stopped\n    environment:\n      BACKUP_CRON: "0 30 3 * * *"\n    volumes:\n      - repository:/mnt/restic\n    volumes_from:\n      - container:jellyfin:ro\nvolumes:\n  repository: {}\n',
      },
      {
        // An image pinned by digest, whose log is not kept, and a private one whose service shares the
        // network of the first. The Automatic update of last night failed.
        name: 'documents', acceptances: [], automatic: { paperless: false }, update: FAILED_UPDATE, automatic_failure: FAILED_UPDATE,
        remembered: { paperless: { image: 'ghcr.io/paperless-ngx/paperless-ngx:2.20', left: { runs: 'paperless of yesterday', why: 'update_failed' } } },
        created_at: ago(135000), updated_at: ago(135000), deployed_at: ago(134500), env: '',
        compose: `# Scanned papers, sorted and searchable.\nservices:\n  paperless:\n    image: ghcr.io/paperless-ngx/paperless-ngx:2.20\n    restart: unless-stopped\n    depends_on: [database]\n    volumes:\n      - papers:/usr/src/paperless/media\n  database:\n    image: ${PINNED_IMAGE}\n    restart: unless-stopped\n    # A log could quote what the papers say: none is kept.\n    logging:\n      driver: none\n    volumes:\n      - database:/var/lib/postgresql\n  scanner:\n    image: ghcr.io/mars-example/scanner:3\n    restart: unless-stopped\n    network_mode: service:paperless\nvolumes:\n  papers: {}\n  database: {}\n`,
      },
      {
        // Every kind of mount, and a changed Network share to apply.
        name: 'music', acceptances: [], created_at: ago(118500), updated_at: ago(26), deployed_at: ago(118000), env: `SONGS_PASSWORD="${INVENTED}"\n`, compose: MUSIC,
      },
      {
        // Its Network share could not be mounted when the server started.
        name: 'cameras', acceptances: [], created_at: ago(41100), updated_at: ago(41100), deployed_at: ago(41000), env: '', compose: CAMERAS,
      },
      {
        // Waits for the Owner: its USB stick comes from .env.
        name: 'home', acceptances: [], created_at: ago(90), updated_at: ago(90), deployed_at: null, env: 'ZIGBEE_STICK=/dev/ttyACM0\n',
        compose: '# Home automation, with a Zigbee USB stick.\nservices:\n  home-assistant:\n    image: ghcr.io/home-assistant/home-assistant:2026.12\n    restart: unless-stopped\n    devices:\n      - ${ZIGBEE_STICK}:/dev/ttyUSB0\n    cap_add: [NET_ADMIN]\n    volumes:\n      - config:/config\nvolumes:\n  config: {}\n',
      },
    ],
    // What the check for Updates knows (updatecheck.js): one service of each kind.
    images: images(
      containers,
      {
        'jellyfin/jellyfin:10.11': { digest: 'jellyfin of yesterday' },
        // Its update fails, and it returns to the image it runs.
        'ghcr.io/paperless-ngx/paperless-ngx:2.20': { digest: 'paperless of yesterday', fails: 'its healthcheck fails' },
        'mazzolino/restic:1.8': { failure: 'timeout' },
        'ghcr.io/mars-example/scanner:3': { reason: 'sign_in_required' },
      },
      {
        'jellyfin/jellyfin:10.11': { digest: 'jellyfin of yesterday', at: ago(300) },
        'fallenbagel/jellyseerr:2': { digest: 'fallenbagel/jellyseerr:2 today', at: ago(300) },
        'ghcr.io/paperless-ngx/paperless-ngx:2.20': { digest: 'paperless of yesterday', at: ago(300) },
        'ghcr.io/mars-example/scanner:3': { reason: 'sign_in_required', at: ago(300) },
        'ghcr.io/mars-example/lan-probe:1': { digest: 'ghcr.io/mars-example/lan-probe:1 today', at: ago(300) },
        'mazzolino/restic:1.8': { digest: 'mazzolino/restic:1.8 today', failure: 'timeout', at: ago(3180) },
        ...Object.fromEntries(['deluan/navidrome:0.58.5', 'ghcr.io/advplyr/audiobookshelf:2.30.0', 'ghcr.io/blakeblackshear/frigate:0.16.3'].map((image) => [image, { digest: `${image} today`, at: ago(300) }])),
        // Not checked yet: louislam/uptime-kuma:2.
      },
    ),
    lastCheck: { running: false, finished_at: ago(300) },
    volumes: [
      ...['authelia-data', 'caddy-admin', 'caddy-config', 'caddy-data', 'caddy-logs', 'crowdsec-config', 'crowdsec-db'].map((v) => ({
        name: 'marineris_' + v, driver: 'local', mountpoint: `/var/lib/docker/volumes/marineris_${v}/_data`, created_at: ago(220000), stack: 'marineris', system: true,
      })),
      { name: 'media_config', driver: 'local', mountpoint: '/var/lib/docker/volumes/media_config/_data', created_at: ago(147500), stack: 'media', system: false },
      { name: 'media_requests', driver: 'local', mountpoint: '/var/lib/docker/volumes/media_requests/_data', created_at: ago(147500), stack: 'media', system: false },
      { name: 'backup_repository', driver: 'local', mountpoint: '/var/lib/docker/volumes/backup_repository/_data', created_at: ago(141250), stack: 'backup', system: false },
      { name: 'monitoring_data', driver: 'local', mountpoint: '/var/lib/docker/volumes/monitoring_data/_data', created_at: ago(142000), stack: 'monitoring', system: false },
      { name: 'documents_papers', driver: 'local', mountpoint: '/var/lib/docker/volumes/documents_papers/_data', created_at: ago(134500), stack: 'documents', system: false },
      { name: 'documents_database', driver: 'local', mountpoint: '/var/lib/docker/volumes/documents_database/_data', created_at: ago(134500), stack: 'documents', system: false },
      ...[
        ['music_data', 118000], ['music_library', 118000], ['music_songs', 118000, SONGS(INVENTED)], ['music_audiobooks', 118000, AUDIOBOOKS('/volume1/audiobooks')],
        ['cameras_config', 41000], ['cameras_recordings', 41000, RECORDINGS],
      ].map(([name, minutes, options]) => ({ name, driver: 'local', ...(options && { options }), mountpoint: `/var/lib/docker/volumes/${name}/_data`, created_at: ago(minutes), stack: name.split('_')[0], system: false })),
      { name: 'old_backup', driver: 'local', mountpoint: '/var/lib/docker/volumes/old_backup/_data', created_at: ago(300000), system: false },
    ],
    networks: [
      { id: id(101), name: 'bridge', driver: 'bridge', scope: 'local', internal: false },
      { id: id(102), name: 'host', driver: 'host', scope: 'local', internal: false },
      { id: id(103), name: 'marineris-apps', driver: 'bridge', scope: 'local', internal: true, stack: 'marineris', system: true },
      ...['auth', 'docker-api', 'ui'].map((n, i) => ({ id: id(110 + i), name: 'marineris_' + n, driver: 'bridge', scope: 'local', internal: true, stack: 'marineris', system: true })),
      ...['crowdsec', 'edge', 'outbound'].map((n, i) => ({ id: id(120 + i), name: 'marineris_' + n, driver: 'bridge', scope: 'local', internal: false, stack: 'marineris', system: true })),
      { id: id(130), name: 'media_default', driver: 'bridge', scope: 'local', internal: false, stack: 'media' },
      { id: id(132), name: 'backup_default', driver: 'bridge', scope: 'local', internal: false, stack: 'backup' },
      { id: id(133), name: 'documents_default', driver: 'bridge', scope: 'local', internal: false, stack: 'documents' },
      { id: id(134), name: 'devices_default', driver: 'bridge', scope: 'local', internal: false, stack: 'devices' },
      { id: id(135), name: 'music_default', driver: 'bridge', scope: 'local', internal: false, stack: 'music' },
      { id: id(136), name: 'cameras_default', driver: 'bridge', scope: 'local', internal: false, stack: 'cameras' },
      { id: id(131), name: 'monitoring_default', driver: 'bridge', scope: 'local', internal: false, stack: 'monitoring' },
    ],
    configs: { caddy: configs.caddy, authelia: configs.authelia },
    history: [
      { id: 9, component: 'authelia', created_at: ago(38), actor: 'system', reason: 'startup', status: 'applied', error: '', inputs: inputs(TOTP, true) },
      { id: 8, component: 'authelia', created_at: ago(65000), actor: 'admin', reason: 'Override saved', status: 'superseded', error: '', inputs: inputs(TOTP) },
      { id: 7, component: 'caddy', created_at: ago(70000), actor: 'admin', reason: 'Override saved', status: 'applied', error: '', inputs: inputs(SAMPLE) },
      { id: 6, component: 'caddy', created_at: ago(75000), actor: 'admin', reason: 'route docs added', status: 'superseded', error: '', inputs: inputs() },
      { id: 5, component: 'caddy', created_at: ago(80000), actor: 'admin', reason: 'domain valles.example added', status: 'superseded', error: '', inputs: inputs() },
      { id: 4, component: 'authelia', created_at: ago(100000), actor: 'admin', reason: 'route nas added', status: 'superseded', error: '', inputs: inputs('', false, { inactivity: 3600 }) },
      // Made before versions recorded their inputs.
      { id: 3, component: 'caddy', created_at: ago(100000), actor: 'admin', reason: 'route nas added', status: 'superseded', error: '' },
      { id: 2, component: 'caddy', created_at: ago(100500), actor: 'admin', reason: 'route nas: upstream unreachable during health check', status: 'rolled_back', error: 'health check failed: probe listener did not answer' },
      { id: 1, component: 'caddy', created_at: ago(145000), actor: 'admin', reason: 'route jellyfin added', status: 'superseded', error: '' },
    ],
    audit: [
      ['stack.update.return', 'documents', 'paperless', 296, 'Marineris'],
      ['stack.update.end', 'documents', 'paperless; paperless: its healthcheck fails', 296.1, 'Marineris', false],
      ['stack.create', 'home', '', 90],
      ['stack.service.update', 'music/audiobookshelf', '', 26],
      ['stack.deploy', 'cameras', '', 41000],
      ['stack.deploy', 'music', '', 118000],
      ['oidc_client.create', 'Grafana', 'client ID grafana; domain valles.example; Callback addresses: https://grafana.valles.example/login/generic_oauth; access: any User', 700],
      ['oidc_client.create', 'Immich', 'client ID immich; domain mars.example; Callback addresses: https://photos.mars.example/auth/login, https://photos.mars.example/user-settings, app.immich:///oauth-callback; access: Restricted to Group family, User admin', 60000],
      ['override.suspend', 'authelia', 'after: startup', 38, 'system'],
      ['override.save', 'authelia', '', 65000],
      ['override.save', 'caddy', '', 70000],
      ['route.create', 'share', 'share.mars.example', 47500],
      ['route.create', 'blog', 'blog.mars.example', 50000],
      ['route.create', 'docs', 'docs.valles.example', 75000],
      ['domain.create', 'valles.example', '', 80000],
      ['route.create', 'nas', 'nas.mars.example', 100000],
      ['config.rollback', 'caddy', 'automatic: health check failed', 100500],
      ['route.create', 'status', 'status.mars.example', 140000],
      ['stack.deploy', 'documents', '', 134500],
      ['stack.deploy', 'backup', '', 141250],
      ['stack.deploy', 'monitoring', '', 142000],
      ['stack.deploy', 'devices', '', 142100],
      ['route.create', 'jellyfin', 'media.mars.example', 145000],
      ['stack.deploy', 'media', '', 147500],
      ['dns_profile.test', 'OVH personal / mars.example', '', 149500],
      ['dns_profile.test', 'OVH personal / mars.example', 'OVHcloud API error (status code 403): Client::Forbidden: "This credential is not valid"', RENEWED + 23, 'admin', false],
      ['dns_profile.test', 'OVH personal / mars.example', '', RENEWED + 4],
      ['webhook.add', 'Mobile', 'ntfy.sh', 58000],
      ['webhook.test', 'Mobile', 'ntfy.sh: HTTP 200', 57999],
      ['alert.settings', '', 'critical Alerts sent to: E-mail → E-mail, Mobile; warnings sent to: E-mail → Mobile', 57990],
      ['stack.automatic_failure.close', 'media', '', FAILED_MEDIA - 262],
      ['stack.service.automatic', 'media/jellyfin', 'off', FAILED_MEDIA - 264],
      ['stack.update.return', 'media', 'jellyfin', FAILED_MEDIA, 'Marineris'],
      ['stack.update.end', 'media', 'jellyfin; jellyfin: it restarted', FAILED_MEDIA + 0.1, 'Marineris', false],
      ['webhook.add', 'Family Discord', 'discord.com', 17242],
      ['webhook.test', 'Family Discord', 'discord.com: HTTP 204', 17240],
      ['alert.mute', 'Service unhealthy: plex of media', '', PLEX_GONE + 150],
      ['stack.deploy', 'media', '', PLEX_GONE],
      ['alert.mute', 'Disk nearly full: Backup', '', BACKUP_FULL - 310],
      ['passkey.register', 'admin', 'Laptop', 215000],
      ['login', 'admin', 'passkey', 5],
    ]
      .sort((a, b) => a[3] - b[3])
      .map(([action, target, details, minutes, actor = 'admin', success = true], i, all) => ({
        id: all.length - i, at: ago(minutes), actor, ip: actor === 'admin' ? '203.0.113.24' : '', action, target, success, details,
      })),
    openAlerts: [
      { id: 'alert-11', kind: 'service', type: 'service_looping', subject: 'documents/scanner', stack: 'documents', level: 'critical', opened_at: ago(LOOPS - 1) },
      { id: 'alert-13', kind: 'service', type: 'service_stopped', subject: 'cameras/frigate', stack: 'cameras', level: 'critical', share: 'cameras_recordings', opened_at: ago(SERVER_STARTED - 5) },
      { id: 'alert-10', kind: 'automatic_update', type: 'automatic_update_failed', subject: 'documents', stack: 'documents', level: 'warning', opened_at: FAILED_UPDATE.ended_at },
      { id: 'alert-9', kind: 'disk', type: 'disk_full', subject: 'Backup', level: 'warning', opened_at: ago(BACKUP_FULL), muted_by: 'admin', muted_at: ago(BACKUP_FULL - 310) },
      { id: 'alert-12', kind: 'override', type: 'configuration', subject: 'authelia', level: 'warning', opened_at: ago(38) },
    ],
    // The last closed first.
    closedAlerts: [
      { id: 'alert-8', kind: 'service', type: 'service_unhealthy', subject: 'media/plex', stack: 'media', level: 'warning', opened_at: ago(PLEX_GONE + 192), closed_at: ago(PLEX_GONE), why: 'ended', muted_by: 'admin' },
      { id: 'alert-7', kind: 'component', type: 'component_down', subject: 'CrowdSec', level: 'critical', opened_at: ago(8655), closed_at: ago(8640), why: 'ended' },
      { id: 'alert-6', kind: 'service', type: 'service_unhealthy', subject: 'monitoring/uptime-kuma', stack: 'monitoring', level: 'warning', opened_at: ago(17330), closed_at: ago(17291), why: 'ended' },
      { id: 'alert-5', kind: 'automatic_update', type: 'automatic_update_failed', subject: 'media', stack: 'media', level: 'warning', opened_at: ago(FAILED_MEDIA), closed_at: ago(FAILED_MEDIA - 262), why: 'by_hand', closed_by: 'admin' },
      { id: 'alert-3', kind: 'certificate', type: 'certificate_late', subject: '*.mars.example, mars.example', level: 'warning', opened_at: ago(RENEWED + 2 * 1440), closed_at: ago(RENEWED - 20), why: 'ended' },
      { id: 'alert-4', kind: 'dns_profile', type: 'dns_profile', subject: 'OVH personal', level: 'warning', opened_at: ago(RENEWED + 23), closed_at: ago(RENEWED + 4), why: 'ended' },
      { id: 'alert-2', kind: 'automatic_update', type: 'automatic_update_failed', subject: 'wiki', level: 'warning', opened_at: ago(FAILED_WIKI), closed_at: ago(FAILED_WIKI - 1440), why: 'ended' }, // deleted since
    ],
    alertSettings: { off: [], disk_percent: 90, memory_percent: 95, left_out: [], critical_to: ['email', 'webhook:1'], warning_to: ['webhook:1'] },
    webhooks: [
      // Last used for the Override suspended 38 minutes ago: a message waits until
      // the Alert is two minutes old, then a minute.
      { id: 1, name: 'Mobile', format: 'ntfy', address: 'https://ntfy.sh/mars-server-demo', token: '', place: 'internet', last_success_at: ago(35) },
      { id: 2, name: 'Family Discord', format: 'discord', address: 'https://discord.com/api/webhooks/1/demo', token: '', place: 'internet', last_success_at: ago(17240) },
    ],
    // When the certificates that were renewed late were, by their first name.
    renewedLate: { '*.mars.example': ago(RENEWED) },
    brand: { name: '', accent: '', images: { favicon: '', logo: '', background: '' } },
    passkeys: [{ id: 'ZGVtby1sYXB0b3A', name: 'Laptop', created_at: ago(215000), last_used_at: ago(5) }],
    started: now - SERVER_STARTED * 60000,
  };
}
