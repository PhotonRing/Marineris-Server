// The address that leads straight to the graphs of a container, on the Containers
// page. Any container of a service made outside Marineris leads to the graphs of
// the whole service; one that has a page in a stack is sent there.
const METRICS = /^\/containers\/([\w.-]+)\/metrics$/; // Docker's names have nothing to escape

export const containerMetricsAddress = (container) => `/containers/${container}/metrics`;

// readContainerAddress gives the container whose graphs an address leads to, ''
// without one.
export const readContainerAddress = (path) => METRICS.exec(path)?.[1] ?? '';
