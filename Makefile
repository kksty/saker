
BIN     ?= bin
GATE_ARGS ?=
TARGET_OS := $(shell go env GOOS)
EXE     := $(if $(filter windows,$(TARGET_OS)),.exe,)
TAGS    := forceposix emptytemplates noembed osusergo full sqlite $(if $(filter windows,$(TARGET_OS)),,netgo)

HARNESS_DIR ?= .build/harness-src

.PHONY: gate manifest harness repair web run test race fmt clean

gate:
	go run ./cmd/saker-gate $(GATE_ARGS)

manifest:
	go run ./cmd/saker-gate -manifest-only $(GATE_ARGS)

harness:
	@test -f "$(HARNESS_DIR)/go.mod" || { \
	  echo "找不到 $(HARNESS_DIR)/go.mod：本仓库不内置 harness 源码。" >&2; \
	  echo "先单独 clone kksty/cyber-harness 的 saker/fixes，再用 HARNESS_DIR 指过去，例如：" >&2; \
	  echo "  git clone --branch saker/fixes https://github.com/kksty/cyber-harness.git .build/harness-src" >&2; \
	  echo "  make harness HARNESS_DIR=.build/harness-src" >&2; \
	  exit 1; \
	}
	cd "$(HARNESS_DIR)" && go build -tags "$(TAGS)" -o "$(CURDIR)/$(BIN)/cyber-harness$(EXE)" ./cmd/cyber-harness
	cd "$(HARNESS_DIR)" && go build -tags "$(filter-out full,$(TAGS))" -o "$(CURDIR)/$(BIN)/cyber-scan$(EXE)" ./cmd/cyber-scan
	@echo "ok: $(BIN)/cyber-harness$(EXE) + cyber-scan$(EXE)"

repair:
	go build -o "$(BIN)/saker-repair$(EXE)" ./cmd/saker-repair
	@echo "ok: $(BIN)/saker-repair$(EXE)"

web:
	pnpm install
	pnpm build
	@echo "ok: internal/web/static"

run:
	go run ./cmd/saker --addr 127.0.0.1:8080 --data ./data --harness ./$(BIN)/cyber-harness$(EXE) --scan ./$(BIN)/cyber-scan$(EXE)

test:
	go test ./cmd/... ./internal/...

RACE_PKGS ?= ./internal/api ./internal/lifecycle ./internal/verifier ./internal/store ./internal/decider ./internal/board ./internal/collab

race:
	@command -v "$$(go env CC)" >/dev/null 2>&1 || { \
	  echo "race 检测需要 C 工具链（cgo）：本机没有 $$(go env CC)。" >&2; \
	  echo "请用 WSL/Docker/Linux 跑 make race，或安装 MinGW-w64（见 CONTRIBUTING）" >&2; \
	  exit 1; \
	}
	CGO_ENABLED=1 go test -race -count=1 -timeout 30m $(RACE_PKGS)

fmt:
	gofmt -w cmd internal

clean:
	rm -rf $(BIN)
