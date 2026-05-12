import { useWebSocket } from '@vueuse/core';
import { fetchChatSkills, fetchChatTools } from '@/service/api/chat';

export const useChatStore = defineStore(SetupStoreId.Chat, () => {
  const conversationId = ref<string>('');
  const input = ref<Api.Chat.Input>({ message: '' });

  const list = ref<Api.Chat.Message[]>([]);
  const tools = ref<any[]>([]);
  const skills = ref<any[]>([]);
  const loadingTools = ref(false);
  const loadingSkills = ref(false);

  async function fetchTools() {
    loadingTools.value = true;
    const { data, error } = await fetchChatTools();
    if (!error) {
      tools.value = data || [];
    }
    loadingTools.value = false;
  }

  async function fetchSkills() {
    loadingSkills.value = true;
    const { data, error } = await fetchChatSkills();
    if (!error) {
      skills.value = data || [];
    }
    loadingSkills.value = false;
  }

  const store = useAuthStore();

  const {
    status: wsStatus,
    data: wsData,
    send: wsSend,
    open: wsOpen,
    close: wsClose
  } = useWebSocket(`/proxy-ws/chat/${store.token}`, {
    autoReconnect: true
  });

  const scrollToBottom = ref<null | (() => void)>(null);

  return {
    input,
    conversationId,
    list,
    tools,
    skills,
    loadingTools,
    loadingSkills,
    fetchTools,
    fetchSkills,
    wsStatus,
    wsData,
    wsSend,
    wsOpen,
    wsClose,
    scrollToBottom
  };
});
