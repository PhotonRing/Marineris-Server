// The volumes that stay when a stack is deleted with its volumes, as the API
// lists them (KeptVolume in internal/stacks/shared_volumes.go).

const why = (v) => {
  if (v.unread) return `the file of the stack ${v.stack} cannot be read, and may name it`;
  return v.stack ? `the stack ${v.stack} uses it` : `the container ${v.container} uses it`;
};

// What toast() says of a deleted stack.
export function deletedToast(name, answer) {
  const kept = answer?.kept_volumes || [];
  if (!kept.length) return [`Stack ${name} deleted`];
  return [[`Stack ${name} deleted, except:`, ...kept.map((v) => `Volume ${v.name}: ${why(v)}`)].join('\n'), 'warn'];
}
