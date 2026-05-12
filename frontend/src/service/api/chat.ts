import { request } from '../request';

/**
 * 获取可用工具列表
 */
export function fetchChatTools() {
  return request<any[]>({
    url: '/chat/tools',
    method: 'get'
  });
}

/**
 * 获取已生成 skill 列表
 */
export function fetchChatSkills() {
  return request<any[]>({
    url: '/chat/skills',
    method: 'get'
  });
}
