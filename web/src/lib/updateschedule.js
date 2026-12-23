// The daily check for Updates in the Settings form: { enabled, time, zone }.

const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

// What the form shows for the settings in force. Until someone has saved a time
// zone, it proposes this browser's; the time in force is then in UTC.
export const scheduleOf = (settings, proposed = browserZone()) => ({
  enabled: settings.update_check_enabled,
  time: settings.update_check_time,
  zone: settings.update_check_zone || proposed,
});

// Only what differs from the settings in force is sent: saving something else
// never undoes what another Administrator did meanwhile.
export function changedSchedule(schedule, settings) {
  const sent = { update_check_enabled: schedule.enabled, update_check_time: schedule.time, update_check_zone: schedule.zone };
  return Object.fromEntries(Object.entries(sent).filter(([key, value]) => value !== settings[key]));
}

// The time zones to choose from. Browsers leave some out, UTC among them.
export const zones = (current) => [...new Set([...Intl.supportedValuesOf('timeZone'), 'UTC', current])].sort();
