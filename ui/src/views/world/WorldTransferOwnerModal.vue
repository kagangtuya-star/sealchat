<script setup lang="ts">
import { computed, h, onMounted, ref, watch } from 'vue';
import { useChatStore } from '@/stores/chat';
import { useDialog, useMessage, NButton, NTag, NSpace } from 'naive-ui';
import dayjs from 'dayjs';

const props = defineProps<{
  worldId: string;
  worldName?: string;
  visible: boolean;
}>();

const emit = defineEmits<{
  (e: 'transferred', payload: { newOwnerId: string }): void;
}>();

const visible = defineModel<boolean>('visible', { default: false });
const chat = useChatStore();
const message = useMessage();
const dialog = useDialog();

interface MemberRow {
  id: string;
  worldId: string;
  userId: string;
  role: string;
  joinedAt: string;
  username: string;
  nickname: string;
  isBot?: boolean;
  disabled?: boolean;
}

const loading = ref(false);
const transferring = ref(false);
const keyword = ref('');
const pagination = ref({ page: 1, pageSize: 20, total: 0 });
const rows = ref<MemberRow[]>([]);
let loadSeq = 0;

const candidateRows = computed(() => rows.value.filter((row) => row.role !== 'owner'));

const roleLabel = (role: string) => {
  switch (role) {
    case 'owner':
      return '拥有者';
    case 'admin':
      return '管理员';
    case 'spectator':
      return '旁观者';
    default:
      return '成员';
  }
};

const memberDisplayName = (row: MemberRow) => row.nickname || row.username || row.userId;

const unavailableReason = (row: MemberRow) => {
  if (row.isBot) return '机器人不可作为拥有者';
  if (row.disabled) return '已禁用账号不可作为拥有者';
  return '';
};

const columns = computed(() => [
  {
    title: '用户',
    key: 'user',
    minWidth: 180,
    render(row: MemberRow) {
      return h('div', { class: 'world-transfer-owner__user' }, [
        h('div', { class: 'world-transfer-owner__nick' }, memberDisplayName(row)),
        h('div', { class: 'world-transfer-owner__id' }, row.userId),
      ]);
    },
  },
  {
    title: '当前身份',
    key: 'role',
    width: 112,
    render(row: MemberRow) {
      const tags = [
        h(
          NTag,
          {
            type: row.role === 'admin' ? 'info' : 'default',
            size: 'small',
            bordered: false,
          },
          { default: () => roleLabel(row.role) },
        ),
      ];
      if (row.isBot) {
        tags.push(h(NTag, { type: 'warning', size: 'small', bordered: false }, { default: () => '机器人' }));
      } else if (row.disabled) {
        tags.push(h(NTag, { type: 'error', size: 'small', bordered: false }, { default: () => '已禁用' }));
      }
      return h(NSpace, { size: 4, wrap: false }, () => tags);
    },
  },
  {
    title: '加入时间',
    key: 'joinedAt',
    width: 148,
    render(row: MemberRow) {
      return h('span', { class: 'world-transfer-owner__joined' }, dayjs(row.joinedAt).format('YYYY-MM-DD HH:mm'));
    },
  },
  {
    title: '操作',
    key: 'actions',
    width: 120,
    render(row: MemberRow) {
      const reason = unavailableReason(row);
      const disabled = !!reason || transferring.value;
      return h(
        NButton,
        {
          size: 'tiny',
          type: 'warning',
          secondary: true,
          disabled,
          title: reason || undefined,
          onClick: () => handleConfirmTransfer(row),
        },
        { default: () => (reason ? '不可转移' : '转移给 TA') },
      );
    },
  },
]);

const loadMembers = async () => {
  const id = props.worldId;
  if (!id || !visible.value) return;
  const seq = ++loadSeq;
  loading.value = true;
  try {
    const resp = await chat.worldMemberList(id, {
      page: pagination.value.page,
      pageSize: pagination.value.pageSize,
      keyword: keyword.value.trim(),
    });
    if (seq !== loadSeq || id !== props.worldId) return;
    rows.value = resp.items || [];
    pagination.value.total = resp.total || 0;
  } catch (err: any) {
    if (seq !== loadSeq) return;
    message.error(err?.response?.data?.message || '加载成员失败');
  } finally {
    if (seq === loadSeq) {
      loading.value = false;
    }
  }
};

const handleSearch = () => {
  pagination.value.page = 1;
  void loadMembers();
};

const handleConfirmTransfer = (row: MemberRow) => {
  const id = props.worldId;
  if (!id || transferring.value || unavailableReason(row)) return;
  const targetName = memberDisplayName(row);
  const worldLabel = props.worldName ? `「${props.worldName}」` : '当前世界';
  dialog.warning({
    title: '确认转移世界所有权',
    content: `确定要将${worldLabel}的所有权转移给「${targetName}」（${row.userId}）吗？转移后对方将成为新的世界拥有者并获得最高权限，您将被降级为管理员（之后可退出世界），该操作无法自行撤销。`,
    positiveText: '确认转移',
    negativeText: '取消',
    maskClosable: false,
    onPositiveClick: async () => {
      if (transferring.value) return false;
      transferring.value = true;
      try {
        await chat.worldTransferOwner(id, row.userId);
        message.success(`已将世界所有权转移给「${targetName}」`);
        visible.value = false;
        emit('transferred', { newOwnerId: row.userId });
      } catch (err: any) {
        message.error(err?.response?.data?.message || '转移世界所有权失败');
        return false;
      } finally {
        transferring.value = false;
      }
    },
  });
};

const handlePageChange = (page: number) => {
  pagination.value.page = page;
  void loadMembers();
};

const handlePageSizeChange = (pageSize: number) => {
  pagination.value.pageSize = pageSize;
  pagination.value.page = 1;
  void loadMembers();
};

watch(
  () => visible.value,
  (val) => {
    if (val) {
      keyword.value = '';
      pagination.value.page = 1;
      void loadMembers();
    }
  },
);

watch(
  () => props.worldId,
  () => {
    rows.value = [];
    pagination.value.page = 1;
    pagination.value.total = 0;
    if (visible.value) {
      void loadMembers();
    }
  },
);

onMounted(() => {
  if (visible.value) {
    void loadMembers();
  }
});
</script>

<template>
  <n-modal
    :show="visible"
    preset="card"
    title="转移世界所有权"
    class="sc-fluid-modal sc-manage-modal"
    :bordered="false"
    @update:show="(val: boolean) => visible = val"
  >
    <div class="sc-manage-modal__body">
      <n-alert type="warning" :bordered="false">
        选择一名当前世界成员作为新的世界拥有者。转移后您将自动降级为管理员，可继续管理或退出世界。
      </n-alert>
      <div class="sc-manage-toolbar">
        <n-input
          v-model:value="keyword"
          placeholder="搜索用户ID / 用户名 / 昵称"
          clearable
          @keyup.enter="handleSearch"
          @clear="handleSearch"
        />
        <n-button secondary @click="handleSearch">搜索</n-button>
      </div>
      <div class="sc-modal-table-scroll">
        <n-data-table
          :columns="columns"
          :data="candidateRows"
          :loading="loading"
          :bordered="false"
          :pagination="false"
          :row-key="(row: MemberRow) => row.id"
          :scroll-x="580"
          size="small"
        >
          <template #empty>
            <n-empty :description="keyword.trim() ? '未找到匹配的成员' : '暂无可转移的其他成员'" />
          </template>
        </n-data-table>
      </div>
    </div>
    <template #footer>
      <div class="sc-manage-actions">
        <n-pagination
          :page="pagination.page"
          :page-size="pagination.pageSize"
          :item-count="pagination.total"
          show-size-picker
          :page-sizes="[10, 20, 50]"
          size="small"
          @update:page="handlePageChange"
          @update:page-size="handlePageSizeChange"
        />
      </div>
    </template>
  </n-modal>
</template>

<!-- Unscoped: table cells are created with h() inside n-data-table. -->
<style>
.world-transfer-owner__user {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.world-transfer-owner__nick {
  font-weight: 600;
  color: var(--sc-text-primary);
}
.world-transfer-owner__id {
  font-size: 12px;
  font-family: var(--sc-code-font);
  color: var(--sc-text-secondary);
}
.world-transfer-owner__joined {
  white-space: nowrap;
  color: var(--sc-text-secondary);
}
</style>
