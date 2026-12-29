// isUp tells whether a container is one to stop or restart, not to start: it runs,
// or waits for Docker to start it again, as in a loop.
export const isUp = ({ state }) => state === 'running' || state === 'restarting';
