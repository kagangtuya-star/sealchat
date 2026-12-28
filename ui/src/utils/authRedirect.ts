// Only canonical, allowlisted in-app paths may survive authentication.
export const getInviteRedirect = (value: unknown): string | undefined => (
  typeof value === 'string' && value === value.trim() && /^\/invite\/[a-z0-9]{1,64}$/.test(value) ? value : undefined
);

export const getSignInRedirect = (value: unknown): string | undefined => {
  if (typeof value === 'string' && value === value.trim() && /^\/log\/layout\/[a-z0-9]{4,64}$/.test(value)) {
    return value;
  }
  // 讨论区链接：/{worldId}/{channelId}?discussionId={id}
  if (typeof value === 'string' && /^\/[A-Za-z0-9_-]{1,64}\/[A-Za-z0-9_-]{1,64}\?discussionId=[A-Za-z0-9_-]{1,64}$/.test(value)) {
    return value;
  }
  return getInviteRedirect(value);
};
