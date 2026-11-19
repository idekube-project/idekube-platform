// Templates the specs run: idekube-container's coder image, which serves VS
// Code at /coder/ and answers /health.
export const coderImage = 'ghcr.io/idekube-project/idekube-container-coder-base:v0.8.3'

export function coder(name: string, more = '', resources = '{cpu: 500m, memory: 1Gi, storage: 1Gi}'): string {
  return `name: ${name}
image: ${coderImage}
resources: ${resources}
endpoints:
  - {name: VS Code, path: /coder/}
${more}`
}
