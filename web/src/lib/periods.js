// The periods the graphs go back over, as the API names them. last follows
// "the last" in a sentence. averaged: only averages are kept that far back, so that
// the highest value known is an average too.
export const PERIODS = [
  { value: '1h', name: '1 hour', last: 'hour' },
  { value: '24h', name: '24 hours', last: '24 hours' },
  { value: '7d', name: '7 days', last: '7 days', averaged: true },
  { value: '90d', name: '90 days', last: '90 days', averaged: true },
];

// knownPeriod is what the browser remembered, or the first period.
export const knownPeriod = (value) => (PERIODS.some((p) => p.value === value) ? value : PERIODS[0].value);

// refreshSeconds is the time between two readings of a period: a new point comes
// every ten seconds over one hour, much later over the others.
export const refreshSeconds = (period) => (period === '1h' ? 10 : 60);
