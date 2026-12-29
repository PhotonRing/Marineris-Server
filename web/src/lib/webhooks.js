// What the Webhooks page sends and says.

// The request of the form. When a webhook is changed, what is left out stays as
// it is, and an empty token removes the one it has.
export function webhookBody({ name, format, address, token, removeToken }, webhook = null) {
  const body = { name, format };
  if (!webhook || address.trim()) body.address = address;
  if (removeToken) body.token = '';
  else if (token) body.token = token;
  return body;
}

// How a test went: the status of the answer is all that is known of it.
export function outcome({ ok, status }) {
  if (ok) return { ok, text: `Test sent: the webhook answered HTTP ${status}.` };
  return { ok, text: status ? `The test failed: the webhook answered HTTP ${status}.` : 'The test failed: no answer.' };
}
