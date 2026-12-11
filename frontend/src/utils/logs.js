export const MAX_LOGS = 1000;

// Logs have no IDs and only second-resolution timestamps. Preserve every live
// entry: deduplicating by text/time could discard legitimate repeated messages.
export function mergeLogHistory(history, live) {
  return [...history.slice(-MAX_LOGS), ...live.slice(-MAX_LOGS)].slice(-MAX_LOGS);
}
