import { useQuery } from '@tanstack/vue-query'
import { meQuery } from '@/api/query'
import { allows, type Permission } from '@/lib/permissions'

export function useMe() {
  const { data: me } = useQuery(meQuery)
  const can = (permission: Permission) => allows(me.value?.permissions ?? [], permission)
  return { me, can }
}
