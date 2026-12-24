// The addresses of a stack's page.
export const stackAddress = (stack) => `/stacks/${encodeURIComponent(stack)}`;

// metricsAddress leads straight to the graphs of a service of a stack.
export const metricsAddress = (stack, service) => `${stackAddress(stack)}/services/${encodeURIComponent(service)}/metrics`;

// readStackAddress gives the stack of an address, and the service whose graphs it
// leads to, '' without one.
export function readStackAddress(path) {
  const [, , stack = '', services, service = '', tab] = path.split('/').map(decodeURIComponent);
  return { stack, metricsOf: services === 'services' && tab === 'metrics' ? service : '' };
}
