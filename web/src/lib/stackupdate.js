// The Update of a stack, as the API describes it with its services.

// Whether it waits or runs: an outcome says that it is over.
export const isUpdating = (summary) => !!summary?.update && !summary.update.outcome;

export const updatingNote = 'An update of this stack is running. Until it is over, nothing else can change the stack: its logs and icons still work.';

export const updatingTitle = 'An update of this stack is running: it cannot be changed until the update is over';
