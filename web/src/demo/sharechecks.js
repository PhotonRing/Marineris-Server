// What the kinds of share of the static demo have in common
// (internal/stacks/share_fields.go).
export const refused = (field, message) => Object.assign(new Error(`shares: ${message}`), { field });
export const bare = (s) => s.replace(/\$\{[^{}]*\}/g, '');

// The kind of share that the options of a volume of the driver "local" make, '' when
// they make none.
export function kindOf({ type, o = '' }) {
  const flags = String(o).split(',');
  return (!flags.includes('bind') && !flags.includes('rbind') && { nfs: 'NFS', nfs4: 'NFS', cifs: 'SMB' }[type]) || '';
}

const OTHER_MOUNTS = 'bind rbind move remount unbindable runbindable private rprivate shared rshared slave rslave'.split(' ');
// The options that have a field, or that Marineris sets, with what to say of them.
export const takenBy = (said) => Object.fromEntries(Object.entries({ 'suid nosuid dev nodev': 'Marineris always adds nosuid and nodev', 'ro rw': 'use Read-only', ...said }).flatMap(([names, why]) => names.split(' ').map((k) => [k, why])));

export function checkServer(server) {
  if (!server) return 'the name or address of the server is required';
  if (server.includes(',')) return 'the server cannot contain a comma';
  if (isServer(server) || (server !== bare(server) && !server.includes('/') && /^[\w.:-]*$/.test(bare(server)))) return '';
  return `"${server}" is not the name or address of a server (nas.example.com, 192.168.1.10): the folder has its own field`;
}

export const isIPv6 = (server) => /^[\da-f:.]+$/i.test(server) && server.split(':').length > 2;
// A name or an address, without a variable.
export const isServer = (server) => /^[a-z0-9]([\w.-]*[a-z0-9])?$/i.test(server) || isIPv6(server);

export function checkOptions(options, taken) {
  for (const option of options.split(',').filter(Boolean)) {
    const [name, ...rest] = option.split('=');
    const lower = name.toLowerCase();
    if (['password', 'password2', 'passwd', 'pass', 'credentials', 'cred'].includes(lower.trim())) return `${lower} cannot be given here: other options are not kept secret`;
    if (!/^[a-z_][\w.-]*$/i.test(name)) return 'an option is a name, or name=value: separate them with commas, without a variable in a name';
    if (taken[lower]) return `${name} cannot be given here: ${taken[lower]}`;
    if (OTHER_MOUNTS.includes(lower)) return `${name} cannot be used with a share`;
    const value = rest.join('=');
    if (/\s/.test(value) || bare(value).includes('${')) return `the value of ${name} cannot contain spaces, nor a variable with a comma`;
  }
  return '';
}

// Gives the option of one of these names another text, where it is, or adds it at
// the end. Without a text, it is removed.
export function setOption(list, option, ...names) {
  const i = list.findIndex((o) => names.includes(o.split('=')[0]));
  if (i >= 0) list.splice(i, 1, ...(option ? [option] : []));
  else if (option) list.push(option);
}

// Read-only, nosuid and nodev, and the options without a field, in a new list.
export function setCommon(list, s, from) {
  const [before, after] = [from.options, s.options].map((o) => o.split(',').filter(Boolean));
  if (s.options !== from.options) list = list.filter((o) => !before.includes(o));
  if (s.read_only !== from.read_only) setOption(list, s.read_only ? 'ro' : '', 'ro', 'rw');
  for (const flag of ['nosuid', 'nodev']) setOption(list, flag, flag);
  if (s.options !== from.options) list.push(...after);
  return list;
}
