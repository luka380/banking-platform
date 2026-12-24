import { useQuery } from '@tanstack/react-query'
import { getPermissions } from '@/lib/api/permissions'

export function usePermissions() {
  return useQuery({ queryKey: ['permissions'], queryFn: getPermissions })
}
