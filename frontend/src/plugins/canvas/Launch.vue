<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, GraduationCap, Link2, LoaderCircle, LogOut } from 'lucide-vue-next'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { logout } from '@/api/auth'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { safeNext } from '@/router'

// Someone opened IDEKube from an LMS: signed in to IDEKube, they connect who
// they are there to their account once, and go on.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const { me } = useMe()
const id = String(route.params.id)

const launch = useQuery({
  ...apiQuery('/v1/canvas/launches/{id}', () => ({ params: { path: { id } } })),
})

// Connected, the launch goes where it leads: the activity, or back to the
// LMS's frame, which waits for it, when placing one.
function onward(l?: Schemas['LaunchOut']) {
  if (l?.connected !== 'you') return
  if (l.activity) router.replace(`/lti/activities/${l.activity}`)
  else if (window.opener) {
    window.opener.postMessage({ source: 'idekube-canvas' }, location.origin)
    window.close()
  }
}
watch(() => launch.data.value, onward, { immediate: true })

const connect = useAction(
  () => unwrap(api.POST('/v1/canvas/launches/{id}/connect', { params: { path: { id } } })),
  { invalidate: ['canvas'], success: () => t('modules.canvas.connectedNow') },
)
const switching = ref(false)
async function switchAccount() {
  switching.value = true
  // Capture the destination before logout() triggers App.vue's redirect to /login.
  const next = safeNext(route.fullPath)
  try {
    await logout()
    await router.replace(next === '/' ? { name: 'login' } : { name: 'login', query: { next } })
  } finally {
    switching.value = false
  }
}
</script>

<template>
  <main class="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-5 p-5">
    <State
      v-if="launch.error.value"
      :icon="CircleAlert"
      tone="danger"
      :title="t('modules.canvas.openFailed')"
      :body="errorText(launch.error.value)"
    >
      <Button variant="outline" @click="launch.refetch()">{{ t('common.retry') }}</Button>
    </State>
    <div
      v-else-if="!launch.data.value || launch.data.value.activity"
      class="text-muted-foreground flex items-center justify-center gap-2"
      role="status"
    >
      <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />{{ t('common.loading') }}
    </div>
    <article v-else class="border-border bg-card space-y-4 rounded-xl border p-6">
      <header class="flex items-start gap-3">
        <GraduationCap class="text-muted-foreground mt-0.5 size-5 shrink-0" aria-hidden="true" />
        <div>
          <h1 class="text-lg font-semibold">
            {{
              launch.data.value.connected === 'you'
                ? t('modules.canvas.connectedTitle')
                : t('modules.canvas.connectTitle', { platform: launch.data.value.platform })
            }}
          </h1>
          <p class="text-muted-foreground">
            {{
              t('modules.canvas.connectWho', {
                person: launch.data.value.person,
                email: launch.data.value.email || '—',
                course: launch.data.value.course,
              })
            }}
          </p>
        </div>
      </header>
      <p v-if="launch.data.value.connected === 'you'">
        {{ t('modules.canvas.connectedPlacing', { platform: launch.data.value.platform }) }}
      </p>
      <p v-else-if="launch.data.value.connected === 'another'" class="text-destructive">
        {{ t('modules.canvas.connectedElsewhere', { username: me?.username ?? '' }) }}
      </p>
      <p v-else>
        {{ t('modules.canvas.connectBody', { username: me?.username ?? '' }) }}
      </p>
      <footer class="flex flex-wrap justify-end gap-2">
        <Button variant="ghost" :loading="switching" @click="switchAccount">
          <LogOut />{{ t('modules.canvas.switchAccount') }}
        </Button>
        <Button
          v-if="launch.data.value.connected === 'none'"
          :loading="connect.isPending.value"
          @click="connect.mutate(undefined, { onSuccess: onward })"
        >
          <Link2 />{{ t('modules.canvas.connect') }}
        </Button>
      </footer>
    </article>
  </main>
</template>
