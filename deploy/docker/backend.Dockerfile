# syntax=docker/dockerfile:1
# Base images are arguments so that an air-gapped build can point at a mirror.
ARG PYTHON_IMAGE=python:3.12-slim-bookworm
ARG UV_IMAGE=ghcr.io/astral-sh/uv:0.8

FROM ${UV_IMAGE} AS uv

FROM ${PYTHON_IMAGE} AS build
COPY --from=uv /uv /bin/uv
ENV UV_COMPILE_BYTECODE=1 UV_LINK_MODE=copy UV_PYTHON_DOWNLOADS=never
WORKDIR /app
COPY pyproject.toml uv.lock README.md ./
RUN --mount=type=cache,target=/root/.cache/uv uv sync --frozen --no-dev --no-install-project
COPY idekube ./idekube
# The cache keys a local project by its metadata, not its sources: always rebuild it.
RUN --mount=type=cache,target=/root/.cache/uv uv sync --frozen --no-dev --no-editable --reinstall-package idekube

FROM ${PYTHON_IMAGE}
ARG VERSION=dev
ENV IDEKUBE_VERSION=${VERSION} PATH=/app/.venv/bin:${PATH} PYTHONUNBUFFERED=1
RUN useradd --system --uid 10001 --no-create-home idekube
COPY --from=build /app/.venv /app/.venv
USER 10001
EXPOSE 8080
ENTRYPOINT ["idekube"]
CMD ["serve"]
