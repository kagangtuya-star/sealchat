export interface MCPScopeCatalogItem {
  id: string
  description: string
  extra: boolean
}

export type ScopeFilterMode = 'available' | 'selected' | 'all'

export interface MCPScopeGroup {
  key: string
  label: string
  description: string
  items: MCPScopeCatalogItem[]
  availableCount: number
  selectedCount: number
}

interface ScopeCategoryDef {
  key: string
  label: string
  description: string
  prefixes: string[]
}

const SCOPE_CATEGORIES: ScopeCategoryDef[] = [
  {
    key: 'content',
    label: '内容与知识',
    description: '聊天记录、综合搜索、术语、便签与临时附件',
    prefixes: ['chat', 'search', 'glossary', 'note', 'file'],
  },
  {
    key: 'tabletop',
    label: '跑团与协作',
    description: '战报总结、线索箱、频道角色与音频工作台',
    prefixes: ['battle_report', 'clue', 'identity', 'audio'],
  },
  {
    key: 'stage',
    label: '小剧场与布局',
    description: '小剧场演出、频道嵌入与布局频道',
    prefixes: ['theater', 'embed', 'workbench'],
  },
  {
    key: 'channel_app',
    label: '频道应用',
    description: '应用管理、方法调用、共享存储与凭据',
    prefixes: ['channel_app'],
  },
]

const PREFIX_TO_CATEGORY = new Map<string, ScopeCategoryDef>()
for (const category of SCOPE_CATEGORIES) {
  for (const prefix of category.prefixes) {
    PREFIX_TO_CATEGORY.set(prefix, category)
  }
}

const FALLBACK_CATEGORY: ScopeCategoryDef = {
  key: 'other',
  label: '其他权限',
  description: '平台新增或未分类的扩展权限',
  prefixes: [],
}

export function resolveScopeCategory(scopeId: string): ScopeCategoryDef {
  const prefix = scopeId.split(':')[0] || ''
  return PREFIX_TO_CATEGORY.get(prefix) || FALLBACK_CATEGORY
}

export function filterAndGroupScopes(options: {
  catalog: MCPScopeCatalogItem[]
  allowedScopes: string[]
  selectedScopes: string[]
  filter: ScopeFilterMode
  query: string
}): MCPScopeGroup[] {
  const allowedSet = new Set(options.allowedScopes)
  const selectedSet = new Set(options.selectedScopes)
  const keyword = options.query.trim().toLowerCase()

  const buckets = new Map<string, { def: ScopeCategoryDef; items: MCPScopeCatalogItem[]; availableCount: number; selectedCount: number }>()

  for (const scope of options.catalog) {
    const isAllowed = allowedSet.has(scope.id)
    const isSelected = selectedSet.has(scope.id)

    if (options.filter === 'available' && !isAllowed && !isSelected) continue
    if (options.filter === 'selected' && !isSelected) continue

    const def = resolveScopeCategory(scope.id)
    if (keyword) {
      const haystack = `${scope.id} ${scope.description} ${def.label}`.toLowerCase()
      if (!haystack.includes(keyword)) continue
    }

    let bucket = buckets.get(def.key)
    if (!bucket) {
      bucket = { def, items: [], availableCount: 0, selectedCount: 0 }
      buckets.set(def.key, bucket)
    }
    bucket.items.push(scope)
    if (isAllowed) bucket.availableCount += 1
    if (isSelected) bucket.selectedCount += 1
  }

  const orderedKeys = [...SCOPE_CATEGORIES.map((c) => c.key), FALLBACK_CATEGORY.key]
  const result: MCPScopeGroup[] = []
  for (const key of orderedKeys) {
    const bucket = buckets.get(key)
    if (!bucket || bucket.items.length === 0) continue
    result.push({
      key: bucket.def.key,
      label: bucket.def.label,
      description: bucket.def.description,
      items: bucket.items,
      availableCount: bucket.availableCount,
      selectedCount: bucket.selectedCount,
    })
  }
  return result
}
