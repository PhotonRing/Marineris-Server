// What the services use, from the answer of /api/measurements/services.

// mostUsed gives the services with the highest average of a figure, 'cpu' or
// 'memory', five at most.
export const mostUsed = (services, figure) =>
  services
    .filter((s) => s[figure].average !== null)
    .sort((a, b) => b[figure].average - a[figure].average)
    .slice(0, 5);

// sum is null when one of the values is not known: without it, it would look like
// a drop.
const sum = (values) => (values.length && !values.includes(null) ? values.reduce((a, b) => a + b, 0) : null);

// totalOf adds up what a stack uses now, null when none of its services runs:
//   cpu, memory  null when not known
//   network      { in, out }, or null when no service has figures of its own
//   leftOut      the services whose traffic is in no figure of this stack: they use
//                the network of the server, or of a container of something else
export function totalOf(services, stack) {
  const own = services.filter((s) => s.stack === stack && s.running);
  if (!own.length) return null;
  const counted = own.filter((s) => !s.network.elsewhere);
  return {
    cpu: sum(own.map((s) => s.cpu.current)),
    memory: sum(own.map((s) => s.memory.current)),
    network: counted.length ? { in: sum(counted.map((s) => s.network.in)), out: sum(counted.map((s) => s.network.out)) } : null,
    leftOut: own.filter(({ network: { elsewhere } }) => elsewhere && elsewhere.uses !== 'none' && elsewhere.stack !== stack).map((s) => s.name),
  };
}
