BINARIES := gridhelm gridhelm-server gridhelm-agent
TOOLS := $(abspath build/tools)
PROTO := proto/agent/v1/agent.proto

.PHONY: build test lint proto
build:
	@set -e; for arch in arm64 amd64; do \
		for binary in $(BINARIES); do \
			CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -o build/linux-$$arch/$$binary ./cmd/$$binary; \
		done; \
	done

test:
	go test ./...
	python3 -B -m unittest discover -s workers/train

.PHONY: dataset-manifest
export TRAIN VALIDATION TEST
dataset-manifest:
	@python3 -B workers/train/dataset_manifest.py --train "$$TRAIN" --validation "$$VALIDATION" --test "$$TEST"

lint:
	@test -z "$$(gofmt -l cmd internal migrations proto plugins)" || { gofmt -l cmd internal migrations proto plugins; exit 1; }
	go vet ./...

proto:
	@command -v protoc >/dev/null || { printf '%s\n' 'Install protoc (3.15 or later) before running make proto.'; exit 1; }
	GOBIN="$(TOOLS)" go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
	GOBIN="$(TOOLS)" go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
	PATH="$(TOOLS):$$PATH" protoc --go_out=. --go_opt=paths=source_relative \
		--go-grpc_out=. --go-grpc_opt=paths=source_relative $(PROTO)

.PHONY: test-m2
test-m2:
	@test -n "$${GRIDHELM_M2_TEST_DEPLOYMENT_ID:-}" || { echo 'Set GRIDHELM_M2_TEST_DEPLOYMENT_ID to a ready laptop deployment'; exit 1; }
	go test -count=1 -v ./plugins/gateway/litellm -run '^TestLaptopGateway$$'

.PHONY: test-project-keys test-enrollment
test-project-keys:
	@test -n "$${GRIDHELM_TEST_ENGINE_ID:-}" || { echo 'Set GRIDHELM_TEST_ENGINE_ID to the local test engine UUID'; exit 1; }
	GRIDHELM_TEST_PROJECT_KEYS=1 go test -count=1 -v ./cmd/gridhelm -run '^TestProjectKeyPilot$$'

test-enrollment:
	@test -n "$${GRIDHELM_TEST_AGENT_CA:-}" || { echo 'Set GRIDHELM_TEST_AGENT_CA to the laptop test CA'; exit 1; }
	go test -count=1 -v ./internal/server -run '^TestLaptopEnrollment$$'

.PHONY: portal test-portal
portal:
	npm --prefix web ci --no-audit --no-fund
	npm --prefix web run build

test-portal:
	npm --prefix web run test:browser

.PHONY: test-m4
test-m4:
	@test -n "$${GRIDHELM_M4_TEST_DSN:-}" || { echo 'Set GRIDHELM_M4_TEST_DSN to the disposable MacBook database'; exit 1; }
	GRIDHELM_M4_TEST=1 go test -count=1 -v ./internal/agent -run '^TestMacBookOnDemand$$'

DEV_COMPOSE = docker compose --env-file build/dev.env -f docker-compose.dev.yaml
.PHONY: dev-env dev-up dev-down

dev-env: build/dev.env
build/dev.env:
	@mkdir -p build
	@set -eu; umask 077; tmp=$$(mktemp build/dev.env.XXXXXX); trap 'rm -f "$$tmp"' EXIT; \
	  for key in CONTROL_DB_PASSWORD APP_DB_PASSWORD M2_DB_PASSWORD MLFLOW_DB_PASSWORD KEYCLOAK_DB_PASSWORD GRIDHELM_PORTAL_CLIENT_SECRET GRIDHELM_OPERATOR_PASSWORD GRIDHELM_VIEWER_PASSWORD; do \
	    value=$$(openssl rand -hex 32); echo "$$key=$$value"; done > "$$tmp"; \
	  value=$$(openssl rand -hex 32); echo "LITELLM_MASTER_KEY=sk-$$value" >> "$$tmp"; \
	  echo "MLFLOW_EXPERIMENT_ID=0" >> "$$tmp"; ln "$$tmp" "$@"

dev-up: dev-env portal
	$(DEV_COMPOSE) --profile model-images pull vllm-image ollama-image
	$(DEV_COMPOSE) up -d --wait postgres
	$(DEV_COMPOSE) exec -T postgres psql -U gridhelm -d gridhelm -f /docker-entrypoint-initdb.d/10-databases.sql
	$(DEV_COMPOSE) up -d --build --wait --wait-timeout 240
	$(DEV_COMPOSE) exec -T postgres psql -U gridhelm -d gridhelm -v ON_ERROR_STOP=1 < examples/dev/roles.sql
	@set -e; for service in LiteLLM MLflow Prometheus; do curl -fsS --retry 6 --retry-all-errors --max-time 25 -o /dev/null -X POST "http://127.0.0.1:18083/v1/integrations/$$service/verify"; done

dev-down:
	$(DEV_COMPOSE) down

.PHONY: test-cpu-lora
export LORA_IMAGE LORA_BASE
test-cpu-lora:
	@bash workers/train/check_cpu_lora.sh "$$LORA_IMAGE" "$$LORA_BASE"

.PHONY: test-restore
export RESTORE_SEED
test-restore:
	@bash examples/dev/check-restore.sh "$$RESTORE_SEED"
