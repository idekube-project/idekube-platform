import { useI18n } from 'vue-i18n'
import { signInAs } from '@/api/auth'
import { api, unwrap } from '@/api/client'
import { useAction } from './action'
import { confirm } from './confirm'
import { reauthenticated } from './reauth'

/**
 * Acting as another account: after asking, and once the platform knows who
 * asks, the browser sets the session in use aside and acts as the account
 * until the impersonation ends, then comes back to it.
 */
export function useImpersonation() {
  const { t } = useI18n()
  const act = useAction(
    (id: string) =>
      reauthenticated(() =>
        unwrap(api.POST('/v1/users/{user_id}/impersonate', { params: { path: { user_id: id } } })),
      ),
    { invalidate: [] },
  )
  async function actAs(user: { id: string; username: string }) {
    const asked = await confirm({
      title: t('impersonation.title', { user: user.username }),
      body: t('impersonation.body'),
      action: t('impersonation.start'),
    })
    if (asked) act.mutate(user.id, { onSuccess: (tokens) => signInAs(tokens) })
  }
  return { actAs, acting: act.isPending }
}
