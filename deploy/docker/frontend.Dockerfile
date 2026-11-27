# syntax=docker/dockerfile:1
ARG NODE_IMAGE=node:22-alpine
ARG NGINX_IMAGE=nginxinc/nginx-unprivileged:1.27-alpine

FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS build
ARG VERSION=dev
ENV VITE_APP_VERSION=${VERSION}
WORKDIR /app
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM ${NGINX_IMAGE}
# Workspace hosts the pages may call, e.g. https://*.ws.example.org; filled in
# from the environment when the server starts.
ENV IDEKUBE_CONNECT_SRC=""
COPY --from=nginx-conf nginx.conf /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 8080
