// The addresses that open something over the Containers page: the graphs or the log
// of a container. Any container of a service made outside Marineris leads to the
// graphs of the whole service; one that has a page in a stack is sent there.
const VIEW = /^\/containers\/([\w.-]+)\/(metrics|logs)$/; // Docker's names have nothing to escape

export const containerMetricsAddress = (container) => `/containers/${container}/metrics`;
export const containerLogsAddress = (container) => `/containers/${container}/logs`;

// readContainerAddress gives the containers whose graphs and whose log an address
// leads to, each '' without one.
export function readContainerAddress(path) {
  const [, container = '', view] = VIEW.exec(path) ?? [];
  return { metricsOf: view === 'metrics' ? container : '', logsOf: view === 'logs' ? container : '' };
}
