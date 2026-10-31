SHELL := /bin/bash
.DEFAULT_GOAL := build

ROOT_DIR     := $(patsubst %/,%,$(dir $(abspath $(firstword $(MAKEFILE_LIST)))))
MAKEFILE_DIR := $(ROOT_DIR)/scripts/makefile

.PHONY: help

##@ General

help: ## display available target
	@awk 'BEGIN { FS = ":.*## " } \
		/^##@ / { printf "\n\033[1m%s\033[0m\n", substr($$0, 5); next } \
		/^[a-zA-Z0-9_%-]+:.*## / { name = $$1; sub(/%/, "<sub>", name); printf "  \033[36m%-14s\033[0m %s\n", name, $$2 }' $(MAKEFILE_LIST)
	@echo

include $(sort $(wildcard $(MAKEFILE_DIR)/*.mk))
