const fullFormatter = new Intl.NumberFormat('zh-CN');

const toCount = (value: number) => (Number.isFinite(value) && value > 0 ? Math.floor(value) : 0);

/** 完整数字，带千分位。 */
export const formatStatsFull = (value: number) => fullFormatter.format(toCount(value));

/** 紧凑数字：万 / 亿，保留一位小数。 */
export const formatStatsCompact = (value: number) => {
  const count = toCount(value);
  const trim = (n: number) => n.toFixed(1).replace(/\.0$/, '');
  if (count >= 100_000_000) return `${trim(count / 100_000_000)}亿`;
  if (count >= 10_000) return `${trim(count / 10_000)}万`;
  return fullFormatter.format(count);
};

/** 占比；分母为 0 时返回 null，避免把“无数据”显示成 0%。 */
export const statsShare = (part: number, total: number) => {
  const denominator = toCount(total);
  if (denominator === 0) return null;
  return Math.min(1, toCount(part) / denominator);
};
