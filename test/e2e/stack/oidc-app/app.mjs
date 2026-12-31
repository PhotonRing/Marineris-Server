// A small app that signs people in through OpenID Connect, for the browser
// tests on the real stack. It runs in a container that is only on the apps
// network, so its own requests to the portal prove that the network's aliases
// work, and that the portal's certificate is trusted under that name.
//
//   GET /                who is signed in, as JSON
//   GET /login           starts a sign-in; ?callback=/x asks to be sent back
//                        to another address than the registered one,
//                        ?pkce=no leaves PKCE out
//   GET /callback        ends it
//   GET /refresh         uses the refresh token, then says who is signed in
//
// Without a CLIENT_SECRET it is a Public client. SCOPES are those it asks for.
import crypto from 'node:crypto';
import dns from 'node:dns/promises';
import http from 'node:http';
import https from 'node:https';

const { ISSUER, BASE_URL, CLIENT_ID, CLIENT_SECRET, SCOPES } = process.env;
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
  if (c.iss !== ISSUER || ![c.aud].flat().includes(CLIENT_ID) || (nonce && c.nonce !== nonce) || c.exp * 1000 < Date.now()) {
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
    scope: SCOPES,
    ...(url.searchParams.get('pkce') === 'no' ? {} : {
      code_challenge: crypto.createHash('sha256').update(verifier).digest('base64url'), code_challenge_method: 'S256',
    }),
  });
  res.writeHead(302, { Location: to.href }).end();
}

// Asks the portal for tokens: { user, idToken, refreshToken } once checked.
async function askTokens(params, nonce) {
  const provider = await discover();
  const tokens = await call(provider.token_endpoint, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/x-www-form-urlencoded',
      ...(CLIENT_SECRET ? { Authorization: 'Basic ' + Buffer.from(`${encodeURIComponent(CLIENT_ID)}:${encodeURIComponent(CLIENT_SECRET)}`).toString('base64') } : {}),
    },
    body: new URLSearchParams({ ...params, ...(CLIENT_SECRET ? {} : { client_id: CLIENT_ID }) }).toString(),
  });
  const idToken = await checkIDToken(tokens.id_token, provider, nonce);
  const user = await call(provider.userinfo_endpoint, { headers: { Authorization: `Bearer ${tokens.access_token}` } });
  if (user.sub !== idToken.sub) throw new Error('userinfo is about someone else');
  return { user, idToken, refreshToken: tokens.refresh_token };
}

async function finish(url, res) {
  const started = pending.get(url.searchParams.get('state'));
  pending.delete(url.searchParams.get('state'));
  if (!started || !url.searchParams.has('code')) throw new Error(`refused: ${url.search}`);
  const signedIn = await askTokens({
    grant_type: 'authorization_code', code: url.searchParams.get('code'),
    redirect_uri: callback, code_verifier: started.verifier,
  }, started.nonce);
  const id = crypto.randomBytes(16).toString('hex');
  sessions.set(id, signedIn);
  res.writeHead(302, { Location: '/', 'Set-Cookie': `app=${id}; HttpOnly; Secure; Path=/` }).end();
}

const show = (res, { user, idToken, refreshToken } = {}) =>
  res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(user ? { user, idToken, refreshable: !!refreshToken } : null));

http.createServer(async (req, res) => {
  const url = new URL(req.url, BASE_URL);
  try {
    if (url.pathname === '/login') await login(url, res);
    else if (url.pathname === '/callback') await finish(url, res);
    else {
      const id = /app=([0-9a-f]+)/.exec(req.headers.cookie ?? '')?.[1];
      if (url.pathname === '/refresh') {
        const refreshToken = sessions.get(id)?.refreshToken;
        if (!refreshToken) throw new Error('no refresh token');
        sessions.set(id, await askTokens({ grant_type: 'refresh_token', refresh_token: refreshToken }));
      }
      show(res, sessions.get(id));
    }
  } catch (err) {
    // On one line: the error may hold what the request or the portal sent.
    console.error(err.stack.replace(/\r|\n/g, ' '));
    res.writeHead(500, { 'Content-Type': 'text/plain' }).end(`error: ${err.message}`);
  }
}).listen(3000, () => console.log('listening'));
process.on('SIGTERM', () => process.exit(0));
