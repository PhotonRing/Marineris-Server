// What a warning the API gives about an OIDC client is about: a list, empty when
// it is the client as a whole; undefined without this warning. Its codes are in
// internal/api/oidc_warnings.go.
export const warningValues = (client, code) => client?.warnings.find((w) => w.code === code)?.values;
