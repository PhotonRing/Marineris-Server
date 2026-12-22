// The client ID proposed for an OIDC client: its name, in the characters the
// server accepts (internal/validate/oidc.go). '' when too little is left.
export function proposeClientID(name) {
  const id = name
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/^[._-]+/, '')
    .slice(0, 64)
    .replace(/[._-]+$/, '');
  return id.length < 2 ? '' : id;
}
