// What the Webhooks page sends and says.

// What the form says for each format: the address to paste, and the token.
const HINTS = {
  ntfy: {
    placeholder: 'https://ntfy.sh/my-topic',
    address: 'The address of the topic. On a public server like ntfy.sh, whoever knows its name can read it: choose one that is hard to guess.',
    token: 'An access token, if the topic asks for one.',
  },
  gotify: {
    placeholder: 'https://gotify.example.com',
    address: 'The address of the Gotify server, without /message.',
    token: 'That of an application, from the Apps page of Gotify.',
  },
  discord: {
    placeholder: 'https://discord.com/api/webhooks/…',
    address: 'In Discord, open Integrations in the settings of the channel, then Webhooks, and copy the webhook URL.',
    token: '',
  },
  generic: {
    placeholder: 'https://hooks.example.com/path',
    address: 'Where your script or your app receives the JSON.',
    token: 'Sent with each message, as “Authorization: Bearer”.',
  },
};

export const hints = (format) => HINTS[format] ?? HINTS.generic;

// The request of the form. When a webhook is changed, what is left out stays as
// it is, and an empty token removes the one it has. tokens: what the format does
// with a token ("optional", "required" or "none").
export function webhookBody({ name, format, address, token, removeToken }, webhook = null, tokens = 'optional') {
  const body = { name, format };
  if (!webhook || address.trim()) body.address = address;
  if (tokens === 'none') return body;
  if (removeToken && tokens === 'optional') body.token = '';
  else if (token) body.token = token;
  return body;
}

// How a test went: the status of the answer is all that is known of it.
export function outcome({ ok, status }) {
  if (ok) return { ok, text: `Test sent: the webhook answered HTTP ${status}.` };
  return { ok, text: status ? `The test failed: the webhook answered HTTP ${status}.` : 'The test failed: no answer.' };
}
