<script setup lang="ts">
import { onMounted } from 'vue';

const chatStore = useChatStore();
const { skills, loadingSkills: loading } = storeToRefs(chatStore);

async function fetchSkills() {
  await chatStore.fetchSkills();
}

onMounted(() => {
  fetchSkills();
});

defineExpose({ refresh: fetchSkills });
</script>

<template>
  <div class="p-4">
    <div class="flex justify-between items-center mb-4">
      <h2 class="text-xl font-bold">可用 Skill 列表</h2>
      <n-button type="primary" :loading="loading" @click="fetchSkills">刷新</n-button>
    </div>

    <n-spin :show="loading">
      <div v-if="skills.length === 0" class="text-center py-10 text-gray-400">
        暂无可用 Skill
      </div>
      <div v-else class="grid grid-cols-1 md:grid-cols-2 gap-4">
        <n-card v-for="skill in skills" :key="skill.name" :title="skill.name" size="small" hoverable>
          <template #header-extra>
            <n-tag :type="skill.status === 'active' ? 'success' : 'warning'" size="small">
              {{ skill.status || 'unknown' }}
            </n-tag>
          </template>

          <p class="text-gray-600 mb-2">{{ skill.description || '无描述' }}</p>
          <div class="text-xs text-gray-500 mb-1">调用: {{ skill.invokeHint }}</div>
          <div class="text-xs text-gray-500 mb-1">依赖工具: {{ (skill.requiredTools || []).join(', ') || '无' }}</div>
          <div class="text-xs text-gray-400">创建时间: {{ skill.createdAt || '-' }}</div>
        </n-card>
      </div>
    </n-spin>
  </div>
</template>

<style scoped></style>
