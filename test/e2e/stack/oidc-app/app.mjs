// A small app that signs people in through OpenID Connect, for the browser
// tests on the real stack. It runs in a container that is only on the apps
// network, so its own requests to the portal prove that the network's aliases
// work, and that the portal's certificate is trusted under that name.
//
//   GET /                who is signed in, as JSON
//   GET /login           starts a sign-in; ?callback=/x asks to be sent back
//                        to another address than the registered one
//   GET /callback        ends it
import crypto from 'node:crypto';
import dns from 'node:dns/promises';
import http from 'node:http';
import https from 'node:https';

const { ISSUER, BASE_URL, CLIENT_ID, CLIENT_SECRET } = process.env;
const callback = `${BASE_URL}/callback`;

// Docker's DNS is asked directly: the system resolver of some images answers
// *.localhost with the container itself, without asking anyone.
async function lookup(host, options, done) {
  try {
    const addresses = (await dns.resolve4(host)).map((address) => ({ address, family: 4 }));
    if (options.all) done(null, addresses);
    else done(null, addresses[0].address, 4);
  } catch (err) {
    done(err);
  }
}

function call(url, { method = 'GET', headers = {}, body } = {}) {
  return new Promise((resolve, reject) => {
    const req = https.request(url, { method, headers, lookup, timeout: 10_000 }, (res) => {
      let text = '';
      res.on('data', (part) => (text += part));
      res.on('end', () => {
        if (res.statusCode !== 200) reject(new Error(`${method} ${url}: HTTP ${res.statusCode}: ${text}`));
        else resolve(JSON.parse(text));
      });
    });
    req.on('timeout', () => req.destroy(new Error(`${url}: no answer`)));
    req.on('error', reject);
    req.end(body);
  });
}

async function discover() {
  const found = await call(`${ISSUER}/.well-known/openid-configuration`);
  if (found.issuer !== ISSUER) throw new Error(`the issuer is ${found.issuer}, not ${ISSUER}`);
  return found;
}

const json = (part) => JSON.parse(Buffer.from(part, 'base64url'));

async function checkIDToken(token, provider, nonce) {
  const [head, claims, signature] = token.split('.');
  const { alg, kid } = json(head);
  const { keys } = await call(provider.jwks_uri);
  const key = crypto.createPublicKey({ key: keys.find((k) => k.kid === kid), format: 'jwk' });
  if (alg !== 'RS256' || !crypto.verify('sha256', Buffer.from(`${head}.${claims}`), key, Buffer.from(signature, 'base64url'))) {
    throw new Error('the ID token is not signed by the portal');
  }
  const c = json(claims);
  if (c.iss !== ISSUER || ![c.aud].flat().includes(CLIENT_ID) || c.nonce !== nonce || c.exp * 1000 < Date.now()) {
    throw new Error('the ID token is for something else');
  }
  return c;
}

const pending = new Map(); // state -> what the sign-in was started with
const sessions = new Map(); // cookie -> who is signed in

async function login(url, res) {
  const provider = await discover();
  const verifier = crypto.randomBytes(32).toString('base64url');
  const state = crypto.randomBytes(16).toString('hex');
  const nonce = crypto.randomBytes(16).toString('hex');
  pending.set(state, { verifier, nonce });
  const to = new URL(provider.authorization_endpoint);
  to.search = new URLSearchParams({
    response_type: 'code', client_id: CLIENT_ID, state, nonce,
    redirect_uri: url.searchParams.has('callback') ? BASE_URL + url.searchParams.get('callback') : callback,
    scope: 'openid profile email groups',
    code_challenge: crypto.createHash('sha256').update(verifier).digest('base64url'), code_challenge_method: 'S256',
  });
  res.writeHead(302, { Location: to.href }).end();
}

async function finish(url, res) {
  const started = pending.get(url.searchParams.get('state'));
  pending.delete(url.searchParams.get('state'));
  if (!started || !url.searchParams.has('code')) throw new Error(`refused: ${url.search}`);
  const provider = await discover();
  const tokens = await call(provider.token_endpoint, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/x-www-form-urlencoded',
      Authorization: 'Basic ' + Buffer.from(`${encodeURIComponent(CLIENT_ID)}:${encodeURIComponent(CLIENT_SECRET)}`).toString('base64'),
    },
    body: new URLSearchParams({
      grant_type: 'authorization_code', code: url.searchParams.get('code'),
      redirect_uri: callback, code_verifier: started.verifier,
    }).toString(),
  });
  const idToken = await checkIDToken(tokens.id_token, provider, started.nonce);
  const user = await call(provider.userinfo_endpoint, { headers: { Authorization: `Bearer ${tokens.access_token}` } });
  if (user.sub !== idToken.sub) throw new Error('userinfo is about someone else');
  const id = crypto.randomBytes(16).toString('hex');
  sessions.set(id, { user, idToken });
  res.writeHead(302, { Location: '/', 'Set-Cookie': `app=${id}; HttpOnly; Secure; Path=/` }).end();
}

http.createServer(async (req, res) => {
  const url = new URL(req.url, BASE_URL);
  try {
    if (url.pathname === '/login') await login(url, res);
    else if (url.pathname === '/callback') await finish(url, res);
    else {
      const signedIn = sessions.get(/app=([0-9a-f]+)/.exec(req.headers.cookie ?? '')?.[1]) ?? null;
      res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(signedIn));
    }
  } catch (err) {
    console.error(err);
    res.writeHead(500, { 'Content-Type': 'text/plain' }).end(`error: ${err.message}`);
  }
}).listen(3000, () => console.log('listening'));
process.on('SIGTERM', () => process.exit(0));
