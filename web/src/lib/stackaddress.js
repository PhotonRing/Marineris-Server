// The addresses of a stack's page.
export const stackAddress = (stack) => `/stacks/${encodeURIComponent(stack)}`;

// metricsAddress leads straight to the graphs of a service of a stack.
export const metricsAddress = (stack, service) => `${stackAddress(stack)}/services/${encodeURIComponent(service)}/metrics`;

// logsAddress leads to the log of a service of a stack, or of the whole stack.
export const logsAddress = (stack, service = '') => `${stackAddress(stack)}${service && `/services/${encodeURIComponent(service)}`}/logs`;

function decoded(part) {
  try {
    return decodeURIComponent(part);
  } catch {
    return part; // typed by hand: no stack has this name
  }
}

// readStackAddress gives the stack of an address, and what it leads to: the graphs
// or the log of a service, each '' without one, or the log of them all.
export function readStackAddress(path) {
  const [, , stack = '', view, service = '', tab] = path.split('/').map(decoded);
  const of = (wanted) => (view === 'services' && tab === wanted ? service : '');
  return { stack, metricsOf: of('metrics'), logsOf: of('logs'), allLogs: view === 'logs' && !service };
}
