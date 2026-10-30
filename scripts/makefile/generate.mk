# Aggregate code generation. Each generator registers itself with one-line prerequisites
# (codegen: <gen>, codegen-check: <gen>-check) and appends its sources and generated outputs with CODEGEN_PATHS +=.
# CODEGEN_PATHS is never assigned here because includes load alphabetically and an assignment would drop earlier appends.

##@ Codegen

.PHONY: codegen codegen-check codegen-check-staged githooks

codegen: ## run every code generator; generated code is committed together with its sources

codegen-check: ## regenerate into _output/ and fail when committed generated code is stale or edited by hand

codegen-check-staged: codegen-check ## pre-commit check: codegen-check, plus every codegen source and output is staged
	@echo "===========> Checking that codegen sources and outputs are staged"
	@cd $(ROOT_DIR) && untracked="$$(git ls-files --others --exclude-standard -- $(CODEGEN_PATHS))" && \
	if ! git diff --quiet -- $(CODEGEN_PATHS) || [ -n "$$untracked" ]; then \
		echo "unstaged or untracked codegen sources or outputs; run 'make codegen' and 'git add' them:" >&2; \
		git status --short -- $(CODEGEN_PATHS) >&2; \
		exit 1; \
	fi

githooks: ## install scripts/githooks as the repository's git hooks (core.hooksPath; shared by all worktrees)
	@echo "===========> Installing git hooks from scripts/githooks"
	@git -C $(ROOT_DIR) config core.hooksPath scripts/githooks

setup: githooks
