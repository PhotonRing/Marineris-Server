// Whether a compose file declares a Network share: a volume that Docker mounts from
// another machine (ShareOf in internal/stacks/shares.go). It is only used to say that
// a deployment can take long: a file written in a rare way gets no such notice.
export const hasNetworkShare = (compose) =>
  (compose ?? '').split('\n').some((line) => !line.trim().startsWith('#') && /(^|[\s{,"'])type["']?\s*:\s*["']?(nfs4?|cifs)\b/.test(line));
