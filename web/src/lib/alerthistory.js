// Why an Alert closed, in words: why is a code of the API, by the User who closed
// it by hand.
const WORDS = {
  ended: () => 'Ended by itself',
  type_off: () => 'Its type was turned off',
  left_out: () => 'The service was left out',
  by_hand: (by) => (by ? `Closed by ${by}` : 'Closed by hand'),
};

export const whyClosed = ({ why, closed_by: by }) => WORDS[why]?.(by) ?? 'Closed';
