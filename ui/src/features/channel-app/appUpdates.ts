import type { ChannelAppUpdateInfo, WorldChannelApp } from './channelAppApi';

export interface UpdateTarget {
  id: string;
  name: string;
  appId?: string;
  version?: string;
  update?: ChannelAppUpdateInfo;
}

export function managedRemoteApps(apps: WorldChannelApp[]) {
  return apps.filter(app => app.canManage && app.source !== 'template' && app.manifestUrl);
}

export function appSourceLabel(app: WorldChannelApp) {
  if (app.source === 'template') return '平台模板';
  if (app.manifestUrl) return app.sourceType === 'market' ? '应用市场' : '远程清单';
  if (app.sourceType === 'url' || app.sourceType === 'market') return app.canManage ? '链接安装 · 未绑定清单' : '链接安装';
  return '本地上传';
}

export function worldSourceHint(apps: WorldChannelApp[]) {
  if (!apps.length) return '本世界尚未安装应用';
  if (!apps.some(app => app.canManage)) return '仅世界管理员可以检查和更新应用';
  if (managedRemoteApps(apps).length) return '';
  const templates = apps.filter(app => app.source === 'template').length;
  const hints = [];
  if (templates) hints.push('平台模板由平台管理员统一更新');
  if (templates < apps.length) hints.push(`${templates ? '其他应用' : '应用'}需在「远程更新来源」绑定发布清单或 GitHub 仓库链接`);
  return hints.join('；');
}

export function releaseLabel(info?: ChannelAppUpdateInfo) {
  if (info?.lastError) return '检查失败';
  if (!info?.hasUpdate || !info.latestVersion) return '';
  const version = `v${info.latestVersion.replace(/^v/i, '')}`;
  if (!info.compatible) return `${version} 不兼容`;
  return `${info.prerelease ? '预发布' : '可更新'} ${version}`;
}

export function batchHint(targets: UpdateTarget[]) {
  const reasons = new Set(updatePlan(targets).map(row => row.reason).filter(Boolean));
  if (targets.some(item => !item.update?.lastCheckedAt)) reasons.add('尚未检查');
  if (!reasons.size) return '已检查的应用均无新版本';
  const extra = reasons.has('预发布版本') ? '预发布版本仅支持单独更新。' : '';
  return `暂无可批量更新的应用：${[...reasons].join('、')}。${extra}`;
}

export function updatePlan(targets: UpdateTarget[], singleId?: string) {
  const unique = new Map(targets.map(item => [item.id, item]));
  return [...unique.values()].flatMap(item => {
    const info = item.update;
    if (singleId && item.id !== singleId) return [];
    if (!info || (!info.hasUpdate && !info.lastError)) return [];
    const reason = info.lastError ? '检查失败' : !info.compatible ? '版本不兼容'
      : !singleId && info.prerelease ? '预发布版本'
      : !item.appId || !info.latestVersion || (!singleId && !info.batchEligible) ? '请重新检查更新' : '';
    return [{
      id: item.id, name: item.name, current: info.currentVersion || item.version,
      expected: { id: item.appId || '', version: info.latestVersion || '', sha256: info.latestZipSha256 },
      reason, status: 'waiting' as 'waiting' | 'running' | 'success' | 'failed', detail: '',
    }];
  });
}
