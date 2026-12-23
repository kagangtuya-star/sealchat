export type MessageSortBasis = 'typing_start' | 'send_time';

export function resolveMessageSortBasis(worldValues: readonly unknown[], platformValue: unknown): MessageSortBasis {
  for (const value of worldValues) {
    if (value === 'inherit') break;
    if (value === 'typing_start' || value === 'send_time') {
      return value;
    }
  }
  return typeof platformValue === 'string' && platformValue.trim().toLowerCase() === 'send_time'
    ? 'send_time' : 'typing_start';
}
