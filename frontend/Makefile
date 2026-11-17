GIT_VERSION := $(shell git describe --abbrev=0 --tags)
GIT_BRANCH := $(shell git rev-parse --abbrev-ref HEAD)
AUTHOR=davidliyutong

build.docker:
	docker build -t ${AUTHOR}/idekube-frontend:latest .

build.yarn:
	yarn install
	yarn build

build.docker.buildx: build.yarn
	docker buildx build --platform=linux/amd64,linux/arm64 -t ${AUTHOR}/idekube-frontend:${GIT_BRANCH}-latest -t ${AUTHOR}/idekube-frontend:${GIT_BRANCH}-${GIT_VERSION} -t ${AUTHOR}/idekube-frontend:latest -f manifests/docker/Dockerfile .
	docker buildx build --load -t ${AUTHOR}/idekube-frontend:latest -f manifests/docker/Dockerfile .

push.docker.buildx: build.yarn
	docker buildx build --push --platform=linux/amd64,linux/arm64 -t ${AUTHOR}/idekube-frontend:${GIT_BRANCH}-latest -t ${AUTHOR}/idekube-frontend:${GIT_BRANCH}-${GIT_VERSION} -t ${AUTHOR}/idekube-frontend:latest -f manifests/docker/Dockerfile .

test.docker:
	docker run --rm -it -p 8080:80 -e IDEKUBE_BACKEND_URL=https://apiserver.speit.site -e IDEKUBE_DNS_RESOLVER=10.43.0.10 ${AUTHOR}/idekube-frontend:latest

task.generate_client.javascript:
	curl -s http://127.0.0.1:8080/docs/openapi.json -o openapi.json
	python3 scripts/patch_openapi.py openapi.json
	openapi-generator-cli generate -g javascript -i openapi.json --skip-validate-spec -o src/client
	python3 scripts/clean_client.py src/client

task.generate_client.javascript.from_file:
	python3 scripts/patch_openapi.py openapi.json
	openapi-generator-cli generate -g javascript -i openapi.json --skip-validate-spec -o src/client
	python3 scripts/clean_client.py src/client

task.update_branches:
	git checkout speit && git rebase main || git checkout main
	git checkout robotflow && git rebase main || git checkout main