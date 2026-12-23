// Whether a problem reported by the API is a compose.yml older than this
// version of Marineris: what needs the new one is then not offered.
export const isOldCompose = (problem) => problem === 'old_compose';
