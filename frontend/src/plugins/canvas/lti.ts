import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { setTokens } from '@/api/auth'
import { api, unwrap } from '@/api/client'

/**
 * Signs in whoever an LMS launched with the ticket in the page's address,
 * then drops it from the address: a page an LMS lands on is its own sign-in.
 */
export function useLtiSignIn() {
  const route = useRoute()
  const router = useRouter()
  const ready = ref(false)
  const error = ref<unknown>()
  const ticket = route.query.ticket
  if (typeof ticket !== 'string') {
    ready.value = true
    return { ready, error }
  }
  unwrap(api.POST('/v1/auth/exchange', { body: { ticket } })).then(
    (tokens) => {
      setTokens(tokens)
      router.replace({ query: {} })
      ready.value = true
    },
    (reason) => (error.value = reason),
  )
  return { ready, error }
}
