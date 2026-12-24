import { apiClient } from '@/lib/api/axios'
import type { Permission } from '@/types/roles'

export interface PermissionListResponse {
  permissions: Permission[]
}

export async function getPermissions(): Promise<PermissionListResponse> {
  const { data } = await apiClient.get<PermissionListResponse>('/permissions')
  return { ...data, permissions: data.permissions ?? [] }
}
