# 量子密信命令行工具 · 构建脚本
# 用法：make help

BINARY     := qmc
# 主包路径：cmd/qmc 是入口，业务代码都在 internal/ 下
PKG        := ./cmd/qmc
DIST_DIR   := dist
# 部署目录：只安装二进制，配置和日志另有固定目录
DEPLOY_DIR ?= $(HOME)/Projects/python/test
# PATH 里放 qmc 链接的目录
LINK_DIR   ?= $(HOME)/.local/bin
# 产物体积上限（字节）。超过说明二进制又胖了，CI 用它守住。
# modernc SQLite 是纯 Go 实现，会带来额外运行时；预算按新产物实测放宽，
# 仍用于发现异常膨胀。
MAX_SIZE       ?= 12000000
MAX_SIZE_AMD64 ?= 14000000
# 每次 fuzz 的时长
FUZZTIME   ?= 30s

# 版本信息，可用环境变量覆盖：make build VERSION=1.0.0
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
# 显式 BUILD_TIME 优先。GNU date 和 macOS/BSD date 的时间戳参数不同。
ifndef BUILD_TIME
ifneq ($(strip $(SOURCE_DATE_EPOCH)),)
BUILD_TIME := $(shell epoch='$(subst ','"'"',$(SOURCE_DATE_EPOCH))'; \
	if printf '%s\n' "$$epoch" | grep -Eq '^[0-9]+$$'; then \
		date -u -d "@$$epoch" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || \
		date -u -r "$$epoch" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null; fi)
ifeq ($(BUILD_TIME),)
$(error SOURCE_DATE_EPOCH 应为有效的 Unix 秒数)
endif
else
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
endif
endif

LDFLAGS := -s -w \
	-X main.version=$(VERSION) \
	-X main.commit=$(COMMIT) \
	-X main.buildTime=$(BUILD_TIME)

# 需要交叉编译的目标平台
PLATFORMS := darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64
DIST_BINARIES := $(foreach platform,$(PLATFORMS),$(BINARY)-$(subst /,-,$(platform))$(if $(filter windows/%,$(platform)),.exe))

GO ?= go
TARGET_ARCH = $(if $(GOARCH),$(GOARCH),$(shell $(GO) env GOARCH))
SIZE_LIMIT = $(if $(filter amd64,$(TARGET_ARCH)),$(MAX_SIZE_AMD64),$(MAX_SIZE))
# 可选的混淆编译器：go install mvdan.cc/garble@latest
GOBIN_DIR := $(shell $(GO) env GOBIN)
GARBLE    ?= $(shell command -v garble 2>/dev/null || ls $(GOBIN_DIR)/garble 2>/dev/null)

# Go 1.25 之后 encoding/json 的默认实现换成了 json/v2，产物比老实现大 400 多 KB。
# 这里显式关掉它（换回行为一致的 v1 实现），产物能小一截。
# 这个 GOEXPERIMENT 属于实验特性，将来可能被删，所以先探一下支不支持，
# 不支持就照常编译，别把构建搞挂。
GO_EXPERIMENT := $(shell GOEXPERIMENT=nojsonv2 $(GO) list $(PKG) >/dev/null 2>&1 && echo nojsonv2)
GOENV        := $(if $(GO_EXPERIMENT),GOEXPERIMENT=$(GO_EXPERIMENT))
GO_TAGS      := -tags nethttpomithttp2

.DEFAULT_GOAL := help

.PHONY: help
help: ## 显示所有可用目标
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-22s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "  交叉编译单平台：make build-<os>-<arch>"
	@echo "  可选平台：$(PLATFORMS)"
	@echo "  运行目录：$(DEPLOY_DIR)"
	@echo "  PATH 链接目录：$(LINK_DIR)"

.PHONY: build
build: ## 编译本机平台的可执行文件到 ./qmc
	$(GOENV) $(GO) build $(GO_TAGS) -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) $(PKG)

.PHONY: race
race: ## 打开数据竞争检测跑一遍测试
	$(GOENV) $(GO) test $(GO_TAGS) -race -count=1 ./...

.PHONY: fuzz
fuzz: ## 差分 fuzz：随机输入与旧实现（godotenv / 正则）逐条比对
	$(GOENV) $(GO) test ./internal/config/ -run FuzzParseEnv -fuzz FuzzParseEnvStructured -fuzztime $(FUZZTIME)
	$(GOENV) $(GO) test ./internal/config/ -run FuzzParseEnv -fuzz FuzzParseEnvMatchesGodotenv -fuzztime $(FUZZTIME)
	$(GOENV) $(GO) test ./internal/textscan/ -run Fuzz -fuzz FuzzAttrScanners -fuzztime $(FUZZTIME)
	$(GOENV) $(GO) test ./internal/textscan/ -run Fuzz -fuzz FuzzQueryValue -fuzztime $(FUZZTIME)
	$(GOENV) $(GO) test ./internal/geo/ -run Fuzz -fuzz FuzzRemoveSeatSuffix -fuzztime $(FUZZTIME)

.PHONY: size-check
size-check: build ## 检查产物体积是否超过上限（按架构读取 size-limit）
	@set -eu; \
	limit="$(SIZE_LIMIT)"; \
	test -s "$(BINARY)"; \
	size=$$(wc -c < "$(BINARY)"); \
	echo "产物体积 $$size 字节，上限 $$limit 字节"; \
	if [ "$$size" -gt "$$limit" ]; then \
		echo "超出预算 $$((size - limit)) 字节"; exit 1; \
	fi; \
	echo "在预算内"

.PHONY: size-limit
size-limit: ## 打印指定架构的体积上限（GOARCH=amd64 用大的那个）
	@echo "$(SIZE_LIMIT)"

.PHONY: size-check-dist
size-check-dist: ## 检查 dist/ 里已有产物的体积（按架构用对应上限）
	@set -eu; fail=0; found=0; \
	for f in "$(DIST_DIR)/$(BINARY)"-*; do \
		[ -f "$$f" ] || continue; \
		case "$$f" in *.tar.gz) continue;; esac; \
		found=1; \
		case "$$f" in \
			*-amd64|*-amd64.exe) limit=$(MAX_SIZE_AMD64);; \
			*) limit=$(MAX_SIZE);; \
		esac; \
		test -s "$$f"; \
		size=$$(wc -c < "$$f"); \
		echo "$$f: $$size 字节，上限 $$limit 字节"; \
		if [ "$$size" -gt "$$limit" ]; then echo "  超出预算"; fail=1; fi; \
	done; \
	if [ $$found -eq 0 ]; then echo "没有可检查的产物"; exit 1; fi; \
	if [ $$fail -ne 0 ]; then exit 1; fi; \
	echo "全部在预算内"

.PHONY: build-slim
build-slim: ## 用 garble 混淆编译，体积再小约 5%（代价：panic 堆栈不可读）
	@test -x "$(GARBLE)" || { echo "需要先安装 garble：go install mvdan.cc/garble@latest"; exit 1; }
	$(GOENV) $(GARBLE) -tiny build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) $(PKG)
	@ls -l $(BINARY)

.PHONY: build-all
build-all: $(addprefix build-,$(subst /,-,$(PLATFORMS))) ## 交叉编译所有平台到 dist/
	@echo "产物在 $(DIST_DIR)/"

# 每个平台一个目标：make build-linux-amd64
define BUILD_TARGET
.PHONY: build-$(1)-$(2)
build-$(1)-$(2): ## 交叉编译 $(1)/$(2)
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=$(1) GOARCH=$(2) $(GOENV) $(GO) build $(GO_TAGS) -trimpath -ldflags '$(LDFLAGS)' \
		-o $(DIST_DIR)/$(BINARY)-$(1)-$(2)$(if $(filter windows,$(1)),.exe) $(PKG)
endef

$(foreach platform,$(PLATFORMS),$(eval $(call BUILD_TARGET,$(word 1,$(subst /, ,$(platform))),$(word 2,$(subst /, ,$(platform))))))

.PHONY: install
install: build ## 编译并安装到运行目录（DEPLOY_DIR 可覆盖）
	install -m 755 $(BINARY) $(DEPLOY_DIR)/$(BINARY)

.PHONY: link
link: install ## 把运行目录里的 qmc 链到 PATH（默认 ~/.local/bin）
	@mkdir -p $(LINK_DIR)
	@ln -sfn $(DEPLOY_DIR)/$(BINARY) $(LINK_DIR)/$(BINARY)
	@echo "已链接 $(LINK_DIR)/$(BINARY) -> $(DEPLOY_DIR)/$(BINARY)"
	@$(LINK_DIR)/$(BINARY) version

.PHONY: deploy
deploy: install ## 装到运行目录并重装定时任务（按本机后端：launchd / systemd / crontab / 任务计划程序）
	cd $(DEPLOY_DIR) && ./$(BINARY) schedule install

.PHONY: version
version: build ## 打印编译出来的版本信息
	./$(BINARY) version

.PHONY: run
run: ## 本地跑一次：make run ARGS="doctor"
	$(GOENV) $(GO) run $(PKG) $(ARGS)

.PHONY: test
test: ## 跑单元测试
	$(GOENV) $(GO) test -count=1 ./...

.PHONY: test-linux
test-linux: ## 在 Linux 容器里跑一遍定时任务测试（验证 Linux 专属代码）
	@command -v docker >/dev/null || { echo "需要 docker"; exit 1; }
	@set -eu; \
	dir=$$(mktemp -d); \
	trap 'rm -rf "$$dir"' EXIT; \
	arch=$$($(GO) env GOARCH); \
	CGO_ENABLED=0 GOOS=linux GOARCH="$$arch" $(GOENV) $(GO) test -c -o "$$dir/schedule.test" ./internal/schedule; \
	docker run --rm --network none -v "$$dir/schedule.test:/t/schedule.test:ro" alpine:3.20 /t/schedule.test

.PHONY: vet
vet: ## 静态检查
	$(GOENV) $(GO) vet ./...

.PHONY: fmt
fmt: ## 格式化代码
	gofmt -w .

.PHONY: fmt-check
fmt-check: ## 检查格式（CI 用）
	@set -e; files=$$(gofmt -l .); \
	if [ -n "$$files" ]; then printf '%s\n' "$$files"; echo "有文件没格式化"; exit 1; fi

.PHONY: audit
audit: ## 用已安装的 staticcheck 和 gosec 检查全部包
	staticcheck ./...
	gosec ./...

.PHONY: lint
lint: fmt-check vet test ## 格式 + 静态检查 + 测试

.PHONY: tidy
tidy: ## 整理依赖
	$(GOENV) $(GO) mod tidy

.PHONY: checksums
checksums: build-all ## 生成产物校验和
	@set -eu; cd "$(DIST_DIR)"; \
	sums=$$(mktemp .SHA256SUMS.XXXXXX); \
	trap 'rm -f "$$sums"' EXIT; \
	if command -v sha256sum >/dev/null; then \
		sha256sum $(DIST_BINARIES) > "$$sums"; \
	else \
		shasum -a 256 $(DIST_BINARIES) > "$$sums"; \
	fi; \
	mv "$$sums" SHA256SUMS; \
	cat SHA256SUMS

.PHONY: clean
clean: ## 清理构建产物
	rm -rf $(DIST_DIR) $(BINARY) $(BINARY)-attendance
