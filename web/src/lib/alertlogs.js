import { readContainerAddress } from './containeraddress.js';
import { readStackAddress } from './stackaddress.js';

// whoseLogs names the service, or the container, whose log the Alerts lead to at
// this address.
export function whoseLogs(address) {
  const { stack, logsOf } = readStackAddress(address);
  return address.startsWith('/stacks/') ? `${logsOf} of ${stack}` : readContainerAddress(address).logsOf;
}
