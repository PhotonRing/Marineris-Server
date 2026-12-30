// How the lines of the live logs are shown, remembered in this browser: with their
// time or not, long lines wrapped or not.
const KEY = 'marineris-logs';

// knownSettings reads what was remembered; what is missing or unknown is on.
export function knownSettings(text) {
  let kept;
  try {
    kept = JSON.parse(text);
  } catch {
    // Not written by this page.
  }
  return { time: kept?.time !== false, wrap: kept?.wrap !== false };
}

export function rememberedSettings() {
  try {
    return knownSettings(localStorage.getItem(KEY));
  } catch {
    return knownSettings(null); // private browsing
  }
}

export function rememberSettings({ time, wrap }) {
  try {
    localStorage.setItem(KEY, JSON.stringify({ time, wrap }));
  } catch {
    // Private browsing: for this page only.
  }
}
