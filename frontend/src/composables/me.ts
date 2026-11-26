import { useQuery } from '@tanstack/vue-query'
import { meQuery } from '@/api/query'
import { allows, type PermissionRequirement } from '@/lib/permissions'

export function useMe() {
  const { data: me } = useQuery(meQuery)
  const can = (permission: PermissionRequirement) => allows(me.value?.permissions ?? [], permission)
  return { me, can }
}
