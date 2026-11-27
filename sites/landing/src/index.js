// A www. host sends to the same path on the domain itself, which serves the
// files of public/.
export default {
  fetch(request, env) {
    const url = new URL(request.url)
    if (!url.hostname.startsWith('www.')) return env.ASSETS.fetch(request)
    url.hostname = url.hostname.slice('www.'.length)
    return Response.redirect(url.href, 301)
  },
}
